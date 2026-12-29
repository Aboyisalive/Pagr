// SPDX-License-Identifier: AGPL-3.0-only

package websearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A trimmed DuckDuckGo HTML results page in the real markup shape:
// wrapped uddg redirect hrefs, result__a titles, result__snippet
// bodies, plus junk that must be dropped (a javascript: target and a
// duplicate).
const fixturePage = `<html><body>
<div class="result results_links results_links_deep web-result">
  <h2 class="result__title"><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fen.wikipedia.org%2Fwiki%2FMitochondrion&amp;rut=abc">Mitochondrion - <b>Wikipedia</b></a></h2>
  <a class="result__snippet" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fen.wikipedia.org%2Fwiki%2FMitochondrion">A mitochondrion produces most of the cell&#x27;s ATP.</a>
</div>
<div class="result">
  <h2><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fcells">Cells &amp; ATP</a></h2>
  <a class="result__snippet" href="#">ATP is the energy currency.</a>
</div>
<div class="result">
  <h2><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=javascript%3Aalert(1)">Evil</a></h2>
</div>
<div class="result">
  <h2><a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fen.wikipedia.org%2Fwiki%2FMitochondrion">Duplicate</a></h2>
</div>
</body></html>`

func TestParseDuckDuckGoHTML(t *testing.T) {
	results := ParseDuckDuckGoHTML(fixturePage, 5)
	require.Len(t, results, 2, "javascript: target and duplicate dropped")
	assert.Equal(t, 1, results[0].N)
	assert.Equal(t, "Mitochondrion - Wikipedia", results[0].Title)
	assert.Equal(t, "https://en.wikipedia.org/wiki/Mitochondrion", results[0].URL)
	assert.Contains(t, results[0].Snippet, "cell's ATP")
	assert.Equal(t, 2, results[1].N)
	assert.Equal(t, "Cells & ATP", results[1].Title)
	assert.Equal(t, "https://example.com/cells", results[1].URL)

	assert.Len(t, ParseDuckDuckGoHTML(fixturePage, 1), 1, "limit caps results")
	assert.Empty(t, ParseDuckDuckGoHTML("<html><body>no results</body></html>", 5))
}

func TestDuckDuckGoSearch(t *testing.T) {
	var gotQuery, gotUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("q")
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(fixturePage))
	}))
	defer server.Close()

	searcher := NewDuckDuckGo(server.Client())
	searcher.endpoint = server.URL + "/html/"
	results, err := searcher.Search(context.Background(), "what do mitochondria do?", 5)
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, "what do mitochondria do?", gotQuery)
	assert.Contains(t, gotUA, "Mozilla/5.0")
}

func TestDuckDuckGoSearchErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	searcher := NewDuckDuckGo(server.Client())
	searcher.endpoint = server.URL
	_, err := searcher.Search(context.Background(), "q", 5)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "503")

	_, err = searcher.Search(context.Background(), "  ", 5)
	require.Error(t, err)
}

func TestDuckDuckGoSearchTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		_, _ = w.Write([]byte(fixturePage))
	}))
	defer server.Close()
	searcher := NewDuckDuckGo(server.Client())
	searcher.endpoint = server.URL
	searcher.timeout = 50 * time.Millisecond
	_, err := searcher.Search(context.Background(), "q", 5)
	require.Error(t, err)
}

func TestRedirectPolicyRefusesForeignHosts(t *testing.T) {
	via := []*http.Request{{URL: &url.URL{Scheme: "https", Host: "html.duckduckgo.com"}}}
	foreign := &http.Request{URL: &url.URL{Scheme: "https", Host: "169.254.169.254"}}
	assert.Error(t, checkRedirect(foreign, via), "SSRF: redirect off DuckDuckGo refused")
	plainHTTP := &http.Request{URL: &url.URL{Scheme: "http", Host: "html.duckduckgo.com"}}
	assert.Error(t, checkRedirect(plainHTTP, via))
	ok := &http.Request{URL: &url.URL{Scheme: "https", Host: "html.duckduckgo.com"}}
	assert.NoError(t, checkRedirect(ok, via))
	assert.True(t, strings.HasPrefix(duckDuckGoHTML, "https://html.duckduckgo.com/"))
}
