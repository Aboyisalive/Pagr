// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testServiceKey = "test-service-key-secret-12345"

type fakeBucket struct {
	public  bool
	objects map[string][]byte
}

type recordedRequest struct {
	method        string
	path          string
	apikey        string
	authorization string
	xUpsert       string
	contentType   string
}

type fakeSupabase struct {
	mu          sync.Mutex
	buckets     map[string]*fakeBucket
	fail500     bool
	notFound400 bool
	requests    []recordedRequest
}

func newFakeSupabase() *fakeSupabase {
	return &fakeSupabase{buckets: map[string]*fakeBucket{}}
}

func (f *fakeSupabase) addBucket(name string, public bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.buckets[name] = &fakeBucket{public: public, objects: map[string][]byte{}}
}

func (f *fakeSupabase) bucket(name string) (*fakeBucket, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.buckets[name]
	return b, ok
}

func (f *fakeSupabase) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeSupabase) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeSupabase) setFail500(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail500 = v
}

// setNotFound400 makes missing bucket/object answers use the older
// Storage shape: HTTP 400 with a JSON statusCode 404 / not_found body.
func (f *fakeSupabase) setNotFound400(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notFound400 = v
}

func (f *fakeSupabase) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, recordedRequest{
			method:        r.Method,
			path:          r.URL.Path,
			apikey:        r.Header.Get("apikey"),
			authorization: r.Header.Get("Authorization"),
			xUpsert:       r.Header.Get("x-upsert"),
			contentType:   r.Header.Get("Content-Type"),
		})
		fail := f.fail500
		nf400 := f.notFound400
		f.mu.Unlock()
		writeNotFound := func(msg string) {
			w.Header().Set("Content-Type", "application/json")
			if nf400 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"statusCode":"404","error":"not_found","message":"`+msg+`"}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"`+msg+`"}`)
		}

		if fail {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":"boom internal error"}`)
			return
		}

		// r.URL.Path is already percent-decoded by the server, so
		// splitting on "/" recovers the original key segments.
		trimmed := strings.TrimPrefix(r.URL.Path, "/storage/v1/")
		parts := strings.SplitN(trimmed, "/", 3)

		switch {
		case len(parts) >= 1 && parts[0] == "bucket" && len(parts) == 1 && r.Method == http.MethodPost:
			var body struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Public bool   `json:"public"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if _, exists := f.buckets[body.ID]; exists {
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":"already exists"}`)
				return
			}
			f.buckets[body.ID] = &fakeBucket{public: body.Public, objects: map[string][]byte{}}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": body.ID, "name": body.Name, "public": body.Public})

		case len(parts) >= 2 && parts[0] == "bucket" && r.Method == http.MethodGet:
			name := parts[1]
			f.mu.Lock()
			b, ok := f.buckets[name]
			f.mu.Unlock()
			if !ok {
				writeNotFound("Bucket not found")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": name, "name": name, "public": b.public})

		case len(parts) >= 2 && parts[0] == "object" && len(parts) == 2 && r.Method == http.MethodDelete:
			name := parts[1]
			var body struct {
				Prefixes []string `json:"prefixes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if b, ok := f.buckets[name]; ok {
				for _, prefix := range body.Prefixes {
					delete(b.objects, prefix)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"message":"deleted"}`)

		case len(parts) == 3 && parts[0] == "object":
			name, key := parts[1], parts[2]
			f.mu.Lock()
			defer f.mu.Unlock()
			b, ok := f.buckets[name]
			if !ok {
				writeNotFound("Bucket not found")
				return
			}
			switch r.Method {
			case http.MethodPost:
				data, err := io.ReadAll(r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				b.objects[key] = data
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"Key":"`+name+`/`+key+`"}`)
			case http.MethodGet:
				data, ok := b.objects[key]
				if !ok {
					writeNotFound("Object not found")
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(data)
			case http.MethodHead:
				if _, ok := b.objects[key]; !ok {
					writeNotFound("Object not found")
					return
				}
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}

		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"unmatched route"}`)
		}
	})
}

func newSupabaseTestClient(t *testing.T) (*Supabase, *fakeSupabase, *httptest.Server) {
	t.Helper()
	fake := newFakeSupabase()
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	client, err := NewSupabase(srv.URL, testServiceKey, "pagr-blobs")
	require.NoError(t, err)
	return client, fake, srv
}

func assertAuthHeaders(t *testing.T, fake *fakeSupabase) {
	t.Helper()
	for _, req := range fake.recorded() {
		assert.Equal(t, testServiceKey, req.apikey, "%s %s", req.method, req.path)
		assert.Equal(t, "Bearer "+testServiceKey, req.authorization, "%s %s", req.method, req.path)
	}
}

func TestSupabasePutGetRoundtripAndOverwrite(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)
	ctx := context.Background()

	written, err := client.Put(ctx, "sources/abc/file.pdf", bytes.NewReader([]byte("hello")))
	require.NoError(t, err)
	assert.Equal(t, int64(5), written)

	rc, err := client.Get(ctx, "sources/abc/file.pdf")
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	_ = rc.Close()
	assert.Equal(t, "hello", string(got))

	// Overwrite via x-upsert.
	_, err = client.Put(ctx, "sources/abc/file.pdf", bytes.NewReader([]byte("second")))
	require.NoError(t, err)
	rc, err = client.Get(ctx, "sources/abc/file.pdf")
	require.NoError(t, err)
	got, err = io.ReadAll(rc)
	require.NoError(t, err)
	_ = rc.Close()
	assert.Equal(t, "second", string(got))

	assertAuthHeaders(t, fake)
	// The POST carried x-upsert and the octet-stream content type.
	var sawUpsert bool
	for _, req := range fake.recorded() {
		if req.method == http.MethodPost {
			sawUpsert = true
			assert.Equal(t, "true", req.xUpsert)
			assert.Equal(t, "application/octet-stream", req.contentType)
		}
	}
	assert.True(t, sawUpsert)
}

func TestSupabaseGetMissing(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)

	_, err := client.Get(context.Background(), "nope.txt")
	require.ErrorIs(t, err, ErrNotExist)
	assert.Contains(t, err.Error(), "nope.txt")
}

func TestSupabaseExists(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)
	ctx := context.Background()

	exists, err := client.Exists(ctx, "missing.txt")
	require.NoError(t, err)
	assert.False(t, exists)

	_, err = client.Put(ctx, "a/b.txt", bytes.NewReader([]byte("x")))
	require.NoError(t, err)

	exists, err = client.Exists(ctx, "a/b.txt")
	require.NoError(t, err)
	assert.True(t, exists)
	assertAuthHeaders(t, fake)
}

func TestSupabaseDelete(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)
	ctx := context.Background()

	_, err := client.Put(ctx, "a.txt", bytes.NewReader([]byte("x")))
	require.NoError(t, err)

	require.NoError(t, client.Delete(ctx, "a.txt"))
	exists, err := client.Exists(ctx, "a.txt")
	require.NoError(t, err)
	assert.False(t, exists)

	// Deleting a missing key is ok (idempotent).
	require.NoError(t, client.Delete(ctx, "a.txt"))
	require.NoError(t, client.Delete(ctx, "never-existed.txt"))
	assertAuthHeaders(t, fake)
}

func TestSupabasePing(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	ctx := context.Background()

	// Missing bucket -> error.
	err := client.Ping(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")

	fake.addBucket("pagr-blobs", false)
	require.NoError(t, client.Ping(ctx))
	assertAuthHeaders(t, fake)
}

func TestSupabaseEnsureBucketCreatesPrivate(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	ctx := context.Background()

	require.NoError(t, client.EnsureBucket(ctx))
	b, ok := fake.bucket("pagr-blobs")
	require.True(t, ok)
	assert.False(t, b.public, "created bucket must be private")

	// Idempotent: a second call succeeds against the existing private bucket.
	require.NoError(t, client.EnsureBucket(ctx))
	assertAuthHeaders(t, fake)
}

func TestSupabaseEnsureBucketRefusesPublic(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", true)

	err := client.EnsureBucket(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "public")
}

func TestSupabaseInvalidKeysNoHTTPCall(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)
	ctx := context.Background()

	invalid := []string{"", "/etc/passwd", "../escape.txt", "a/../../escape.txt", "..", ".", `a\b.txt`, "a\x00b"}
	before := fake.requestCount()
	for _, key := range invalid {
		_, err := client.Put(ctx, key, bytes.NewReader([]byte("x")))
		assert.ErrorIs(t, err, ErrInvalidKey, "Put(%q)", key)

		_, err = client.Get(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidKey, "Get(%q)", key)

		assert.ErrorIs(t, client.Delete(ctx, key), ErrInvalidKey, "Delete(%q)", key)

		_, err = client.Exists(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidKey, "Exists(%q)", key)
	}
	assert.Equal(t, before, fake.requestCount(), "invalid keys must not trigger HTTP calls")
}

func TestSupabaseServer500DoesNotLeakKey(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.addBucket("pagr-blobs", false)
	fake.setFail500(true)
	ctx := context.Background()

	_, err := client.Put(ctx, "a.txt", bytes.NewReader([]byte("x")))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500")
	assert.Contains(t, err.Error(), "POST")
	assert.NotContains(t, err.Error(), testServiceKey)

	_, err = client.Get(ctx, "a.txt")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), testServiceKey)

	exists, err := client.Exists(ctx, "a.txt")
	require.Error(t, err)
	assert.False(t, exists)
	assert.NotContains(t, err.Error(), testServiceKey)
}

func TestNewSupabaseValidation(t *testing.T) {
	cases := []struct {
		name       string
		baseURL    string
		serviceKey string
		bucket     string
	}{
		{"empty key", "https://proj.supabase.co", "", "pagr-blobs"},
		{"empty bucket", "https://proj.supabase.co", testServiceKey, ""},
		{"bucket slash", "https://proj.supabase.co", testServiceKey, "a/b"},
		{"bucket space", "https://proj.supabase.co", testServiceKey, "a b"},
		{"empty url", "", testServiceKey, "pagr-blobs"},
		{"bad scheme", "ftp://proj.supabase.co", testServiceKey, "pagr-blobs"},
		{"no host", "https://", testServiceKey, "pagr-blobs"},
		{"relative url", "/just/a/path", testServiceKey, "pagr-blobs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewSupabase(tc.baseURL, tc.serviceKey, tc.bucket)
			require.Error(t, err)
		})
	}

	client, err := NewSupabase("https://proj.supabase.co/", testServiceKey, "pagr-blobs")
	require.NoError(t, err)
	assert.Equal(t, "https://proj.supabase.co", client.baseURL)
	assert.Equal(t, "https://proj.supabase.co/storage/v1/object/pagr-blobs/a/b%20c.txt", client.objectURL("a/b c.txt"))
}

// Some Storage versions answer missing bucket/object with HTTP 400 and
// a JSON statusCode 404 body instead of HTTP 404; the driver must treat
// both shapes as not-found (EnsureBucket would otherwise never create).
func TestSupabaseNotFound400Style(t *testing.T) {
	client, fake, _ := newSupabaseTestClient(t)
	fake.setNotFound400(true)
	ctx := context.Background()

	// Bucket missing (400 shape) -> EnsureBucket creates it private.
	require.NoError(t, client.EnsureBucket(ctx))
	b, ok := fake.bucket("pagr-blobs")
	require.True(t, ok)
	assert.False(t, b.public)

	_, err := client.Get(ctx, "sources/missing/file.pdf")
	require.ErrorIs(t, err, ErrNotExist)

	exists, err := client.Exists(ctx, "sources/missing/file.pdf")
	require.NoError(t, err)
	assert.False(t, exists)

	// Delete of a missing object stays idempotent.
	require.NoError(t, client.Delete(ctx, "sources/missing/file.pdf"))
	assertAuthHeaders(t, fake)
}
