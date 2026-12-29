// SPDX-License-Identifier: AGPL-3.0-only

// Package websearch is the Phase 5 web cross-reference search: a
// small, injectable searcher used to verify source-grounded answers
// and to answer (clearly labelled) when the sources do not cover a
// question. The default provider is DuckDuckGo's no-key HTML
// endpoint. Only the user's question text is sent to the search
// provider — never source content, notebook instructions, or chat
// history. Operators can turn the whole feature off with
// PAGR_WEB_CROSS_REFERENCE=false (see internal/config).
package websearch

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultLimit is how many web results a chat turn cross-checks.
	DefaultLimit = 5
	// MaxLimit caps results regardless of what a caller asks for.
	MaxLimit = 8
	// DefaultTimeout bounds one search; chat must degrade, not hang.
	DefaultTimeout = 8 * time.Second
	// MaxQueryChars truncates the question sent to the provider.
	MaxQueryChars = 300

	maxBodyBytes   = 1 << 20
	maxTitleRunes  = 200
	maxSnippetRune = 500

	// duckDuckGoHTML is the fixed search host. The endpoint is not
	// user-configurable: no user-supplied URL is ever fetched, which
	// keeps this SSRF-safe by construction.
	duckDuckGoHTML = "https://html.duckduckgo.com/html/"
	// DuckDuckGo's HTML endpoint has no official API and answers
	// non-browser user agents with a 202 anti-bot page (verified
	// live), so a standard browser UA is used, as other DDG-HTML
	// clients do. Some IPs still get 202s; callers degrade honestly.
	userAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
)

// Result is one web search result. N is the 1-based [Wn] marker
// number assigned in result order.
type Result struct {
	N       int    `json:"n"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

// Searcher searches the web for a query. Implementations must honour
// ctx cancellation and return at most limit results (limit <= 0 means
// DefaultLimit). An empty slice with a nil error means "no results";
// callers treat that the same as a failure (honest degradation).
type Searcher interface {
	Search(ctx context.Context, query string, limit int) ([]Result, error)
}

// DuckDuckGo is the default no-key Searcher over DuckDuckGo's HTML
// results page. HTML scraping is inherently fragile — markup changes
// or anti-bot responses yield zero results or an error, and callers
// degrade honestly rather than fabricating citations.
type DuckDuckGo struct {
	client   *http.Client
	endpoint string // fixed in production; tests point it at httptest
	timeout  time.Duration
}

// NewDuckDuckGo builds the default searcher. A nil client gets a
// client with DefaultTimeout and a redirect policy that only allows
// DuckDuckGo hosts, so a redirect can never bounce the request to an
// arbitrary (e.g. internal) address.
func NewDuckDuckGo(client *http.Client) *DuckDuckGo {
	if client == nil {
		client = &http.Client{
			Timeout:       DefaultTimeout,
			CheckRedirect: checkRedirect,
		}
	}
	return &DuckDuckGo{client: client, endpoint: duckDuckGoHTML, timeout: DefaultTimeout}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return fmt.Errorf("websearch: too many redirects")
	}
	host := strings.ToLower(req.URL.Hostname())
	if req.URL.Scheme != "https" ||
		(host != "duckduckgo.com" && !strings.HasSuffix(host, ".duckduckgo.com")) {
		return fmt.Errorf("websearch: redirect to non-DuckDuckGo host %q refused", host)
	}
	return nil
}

// Search queries DuckDuckGo HTML and parses the result list.
func (d *DuckDuckGo) Search(ctx context.Context, query string, limit int) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("websearch: empty query")
	}
	if runes := []rune(query); len(runes) > MaxQueryChars {
		query = string(runes[:MaxQueryChars])
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}

	endpoint, err := url.Parse(d.endpoint)
	if err != nil {
		return nil, fmt.Errorf("websearch: bad endpoint: %w", err)
	}
	params := endpoint.Query()
	params.Set("q", query)
	endpoint.RawQuery = params.Encode()

	timeout := d.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("websearch: build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html")

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("websearch: duckduckgo request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("websearch: duckduckgo returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("websearch: read duckduckgo response: %w", err)
	}
	return ParseDuckDuckGoHTML(string(body), limit), nil
}

var (
	// Result anchors: <a rel="nofollow" class="result__a" href="...">title</a>
	resultAnchorRE = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	// Snippet anchors follow their result anchor in the markup.
	snippetAnchorRE = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</a>`)
	tagRE           = regexp.MustCompile(`(?s)<[^>]+>`)
)

// ParseDuckDuckGoHTML extracts results from a DuckDuckGo HTML results
// page. Exported for tests. Result URLs arrive wrapped in a
// //duckduckgo.com/l/?uddg=<encoded> redirect; the real target is
// unwrapped and validated (http/https with a host) — anything else
// (javascript:, relative junk, duplicates) is dropped. The target URL
// is only ever handed to the user as a link; Pagr never fetches it.
func ParseDuckDuckGoHTML(page string, limit int) []Result {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	anchors := resultAnchorRE.FindAllStringSubmatchIndex(page, -1)
	results := make([]Result, 0, limit)
	seen := map[string]bool{}
	for i, loc := range anchors {
		if len(results) >= limit {
			break
		}
		href := html.UnescapeString(page[loc[2]:loc[3]])
		title := cleanText(page[loc[4]:loc[5]], maxTitleRunes)
		target := unwrapResultURL(href)
		if target == "" || title == "" || seen[target] {
			continue
		}
		seen[target] = true
		// The snippet for this result sits between this anchor and
		// the next result anchor.
		end := len(page)
		if i+1 < len(anchors) {
			end = anchors[i+1][0]
		}
		snippet := ""
		if m := snippetAnchorRE.FindStringSubmatch(page[loc[1]:end]); m != nil {
			snippet = cleanText(m[1], maxSnippetRune)
		}
		results = append(results, Result{
			N:       len(results) + 1,
			Title:   title,
			URL:     target,
			Snippet: snippet,
		})
	}
	return results
}

// unwrapResultURL resolves a DuckDuckGo result href to the real
// target, or "" if it is not a safe http/https URL.
func unwrapResultURL(href string) string {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(u.Hostname()), "duckduckgo.com") {
		if target := u.Query().Get("uddg"); target != "" {
			return validWebURL(target)
		}
		return "" // a DuckDuckGo-internal link is not a web citation
	}
	return validWebURL(href)
}

func validWebURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

func cleanText(raw string, maxRunes int) string {
	text := html.UnescapeString(tagRE.ReplaceAllString(raw, " "))
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > maxRunes {
		runes := []rune(text)
		text = strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
	}
	return text
}
