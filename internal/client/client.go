package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
	"github.com/ConductorOne/c1i/internal/redact"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/ConductorOne/c1i/internal/transport"
	"golang.org/x/oauth2"
)

// DefaultMaxRetries is how many times a retryable request is re-attempted
// (in addition to the initial try) when no override is supplied.
const DefaultMaxRetries = transport.DefaultMaxRetries

// loadCredentials resolves the stored client_id/client_secret for baseURL,
// falling back to (and migrating from) the older keychain keys.
// New and Token share it so token minting resolves credentials identically to
// an authenticated request.
func loadCredentials(baseURL string) (clientID, clientSecret string, err error) {
	service := config.KeychainService(baseURL)
	clientID, clientSecret, _, err = keychain.Load(service)
	if err != nil {
		// Older keys, in config.KeychainServices order (:443 before legacy: a
		// :443 login never touched the legacy key, so it may be stale). A miss
		// keeps the primary error, which names the key a login writes.
		olders := config.KeychainServices(baseURL)[1:]
		for _, older := range olders {
			id, secret, _, lerr := keychain.Load(older)
			if lerr != nil {
				continue
			}
			clientID, clientSecret, err = id, secret, nil
			// Migrate: store under the new key, and only delete the older
			// copies once the new one is safely written. Deleting first (or
			// unconditionally) could drop the user's only credentials if
			// Store fails — keychain.Store can error and internally clears
			// the target before writing — forcing a re-login.
			if _, serr := keychain.Store(service, clientID, clientSecret); serr == nil {
				for _, o := range olders {
					_, _ = keychain.Delete(o)
				}
			}
			break
		}
		if err != nil {
			return "", "", &AuthError{fmt.Errorf("loading credentials: %w", err)}
		}
	}
	return clientID, clientSecret, nil
}

// ClearCachedTokenFor removes the cached REST bearer for specific credentials.
// Rotation and logout use it to drop a previous credential's token, which
// ClearCachedToken cannot reach once the stored credential has been replaced.
func ClearCachedTokenFor(baseURL, clientID, clientSecret string) {
	tokensource.InvalidateCachedToken(baseURL, clientID, clientSecret)
}

// ClearCachedToken removes the cached REST bearer for the credentials currently
// selected for baseURL. It is best-effort so logout can still remove credentials
// if their cache path cannot be resolved.
func ClearCachedToken(baseURL string) {
	clientID, clientSecret, err := loadCredentials(baseURL)
	if err != nil {
		return
	}
	tokensource.InvalidateCachedToken(baseURL, clientID, clientSecret)
}

// isTokenError reports whether err came from the token request (a rejected
// grant or any other failure of it). transport.Do fails fast on it: the mint
// already retried, and credentials that were rejected won't fix themselves.
func isTokenError(err error) bool {
	var tokErr *tokensource.TokenError
	var mintErr *tokensource.MintError
	return errors.As(err, &tokErr) || errors.As(err, &mintErr)
}

// Token mints a fresh OAuth2 bearer token from the stored credentials for
// baseURL. It powers `c1i auth token`, giving agents a short-lived bearer to
// drive raw API calls without re-implementing the client_credentials exchange,
// and backs the MCP gateway's own bearer (the gateway accepts the same API
// token).
//
// ctx cancels the call (Ctrl-C / timeout) — see mintWithContext.
func Token(ctx context.Context, baseURL string, opts ...Option) (*oauth2.Token, error) {
	clientID, clientSecret, err := loadCredentials(baseURL)
	if err != nil {
		return nil, err
	}
	tokenSource, err := tokensource.NewTokenSource(ctx, clientID, clientSecret, baseURL, transportOpts(opts)...)
	if err != nil {
		return nil, &AuthError{fmt.Errorf("creating token source: %w", err)}
	}
	return mintWithContext(ctx, tokenSource)
}

// mintWithContext calls ts.Token() but honors ctx cancellation. The
// oauth2.TokenSource interface has no per-call context and tokensource.Token()
// mints on its own background request, so the mint runs on a goroutine and we
// return as soon as ctx is done. The channel is buffered so the goroutine can
// always finish and be collected even after we've returned; the tokensource
// HTTP client has its own timeout, so a hung token host can't keep that
// goroutine (or its socket) alive indefinitely. A mint error is wrapped as
// AuthError (exit 3) unless it is a *tokensource.MintError, which keeps its own
// type; a ctx cancellation returns ctx.Err() unwrapped so callers
// can distinguish it from an authentication failure.
func mintWithContext(ctx context.Context, ts oauth2.TokenSource) (*oauth2.Token, error) {
	type result struct {
		tok *oauth2.Token
		err error
	}
	ch := make(chan result, 1)
	go func() {
		tok, err := ts.Token()
		ch <- result{tok, err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			var mintErr *tokensource.MintError
			if errors.As(r.err, &mintErr) {
				return nil, r.err // not a credential problem; classified by its own type
			}
			return nil, &AuthError{fmt.Errorf("minting token: %w", r.err)}
		}
		return r.tok, nil
	}
}

type Client struct {
	t       *transport.Client
	baseURL string
}

// buildConfig accumulates what Option mutates before a Client is built.
type buildConfig struct {
	maxRetries int
	debug      io.Writer
}

// Option configures a Client (or a Token call) at construction time.
type Option func(*buildConfig)

// WithMaxRetries sets how many times a retryable request (429 or 5xx) is
// re-attempted, in addition to the first try. A negative value is treated as 0
// (no retries). The default is DefaultMaxRetries.
func WithMaxRetries(n int) Option {
	if n < 0 {
		n = 0
	}
	return func(c *buildConfig) { c.maxRetries = n }
}

// WithDebug traces each request attempt to w (see transport.WithDebug); nil
// disables tracing.
func WithDebug(w io.Writer) Option {
	return func(c *buildConfig) { c.debug = w }
}

// transportOpts translates this package's Option (which only cmd/client.go
// and tests construct) into the transport.Option a lower-level package
// (tokensource) accepts, so both the REST client and the token mint it
// depends on share one set of retry/debug settings.
func transportOpts(opts []Option) []transport.Option {
	cfg := resolve(opts)
	return []transport.Option{
		transport.WithMaxRetries(cfg.maxRetries),
		transport.WithDebug(cfg.debug),
	}
}

func resolve(opts []Option) buildConfig {
	cfg := buildConfig{maxRetries: transport.DefaultMaxRetries}
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

// New authenticates to baseURL with the stored client_id/client_secret and
// returns a Client that sends every request through the shared transport
// layer (retry/backoff, timeout, user-agent, debug tracing, the path guard,
// and the redirect trust-scope guard) wrapped around an OAuth2
// client_credentials transport.
func New(ctx context.Context, baseURL string, opts ...Option) (*Client, error) {
	clientID, clientSecret, err := loadCredentials(baseURL)
	if err != nil {
		return nil, err
	}

	tokenSource, err := tokensource.NewCachingTokenSource(ctx, clientID, clientSecret, baseURL, transportOpts(opts)...)
	if err != nil {
		return nil, &AuthError{fmt.Errorf("creating token source: %w", err)}
	}
	return newWithSource(baseURL, tokenSource, opts), nil
}

// NewWithCredentials is New for credentials not (yet) stored: its bearer is
// reused in memory but never written to the on-disk cache.
func NewWithCredentials(ctx context.Context, baseURL, clientID, clientSecret string, opts ...Option) (*Client, error) {
	tokenSource, err := tokensource.NewTokenSource(ctx, clientID, clientSecret, baseURL, transportOpts(opts)...)
	if err != nil {
		return nil, &AuthError{fmt.Errorf("creating token source: %w", err)}
	}
	return newReusing(baseURL, tokenSource, opts), nil
}

func newReusing(baseURL string, mint oauth2.TokenSource, opts []Option) *Client {
	return newWithSource(baseURL, oauth2.ReuseTokenSource(nil, mint), opts)
}

func newWithSource(baseURL string, tokenSource oauth2.TokenSource, opts []Option) *Client {
	// oauth2.NewClient wraps its source in a second ReuseTokenSource. The
	// cacheTokenSource already owns caching and needs Invalidate to take effect
	// before a 401 retry, so compose the transport directly.
	var base http.RoundTripper = &oauth2.Transport{Source: tokenSource}
	// A cached token can be locally-unexpired yet server-rejected; recover by
	// dropping it and re-minting once. Only when the source caches.
	if inv, ok := tokenSource.(tokensource.Invalidator); ok {
		base = &retryOnTokenReject{base: base, invalidate: inv.Invalidate}
	}
	cfg := resolve(opts)
	t := transport.New(base,
		transport.WithMaxRetries(cfg.maxRetries),
		transport.WithDebug(cfg.debug),
		transport.WithNonRetryable(isTokenError),
	)
	return &Client{t: t, baseURL: baseURL}
}

// retryOnTokenReject recovers from a cached access token the server refuses.
// On the first 401 it invalidates the cache and retries once with a freshly
// minted token; a second 401 is a real auth failure and is returned. A 401 is
// rejected before the request is processed, so retrying a mutation is safe. It
// retries only when the body can be rewound, and never on 403 (authenticated
// but forbidden -- a new token of the same identity would not help).
type retryOnTokenReject struct {
	base       http.RoundTripper
	invalidate func()
}

func (r *retryOnTokenReject) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	req2, ok := rewind(req)
	if !ok {
		return resp, nil
	}
	_ = resp.Body.Close()
	r.invalidate()
	return r.base.RoundTrip(req2)
}

// rewind clones req with a fresh copy of its body for a retry, reporting false
// when the body exists but cannot be replayed.
func rewind(req *http.Request) (*http.Request, bool) {
	clone := req.Clone(req.Context())
	if req.Body == nil || req.Body == http.NoBody {
		return clone, true
	}
	if req.GetBody == nil {
		return nil, false
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, false
	}
	clone.Body = body
	return clone, true
}

// CheckRequest applies the guards a send would before any request exists:
// G1, building the request from rawURL (its error is returned as is), then
// G2, transport.CheckPath (a *PathError).
func CheckRequest(method, rawURL string) error {
	req, err := newRequest(context.Background(), method, rawURL, nil)
	if err != nil {
		return err
	}
	return transport.CheckPath(method, req.URL.EscapedPath())
}

// NewForTesting returns a *Client that sends every request through hc's
// transport to baseURL, bypassing loadCredentials and the OAuth mint New
// performs. It exists so a test in another package (e.g. cmd's) can drive a
// command built on the shared client against a real httptest.Server without
// needing valid stored credentials or a live token endpoint. Accepts the same
// Options New does (e.g. WithMaxRetries(0), to keep a test that deliberately
// triggers 5xx/network retries from paying the real exponential backoff). No
// production code path calls this; c1i always authenticates through New.
//
// Mirrors New's WithNonRetryable(isTokenError) too: a testing constructor
// that quietly skipped it would be a trap for any test built on it, since a
// rejected client_credentials grant would then burn the retry budget instead
// of failing on the first attempt.
//
// Only hc.Transport is used (falling back to http.DefaultTransport if nil);
// hc's own Timeout/CheckRedirect/Jar are not, since the returned Client
// applies its own timeout and redirect handling. No caller sets those on the
// http.Client it passes here today.
func NewForTesting(baseURL string, hc *http.Client, opts ...Option) *Client {
	var base http.RoundTripper
	if hc != nil {
		base = hc.Transport
	}
	cfg := resolve(opts)
	t := transport.New(base,
		transport.WithMaxRetries(cfg.maxRetries),
		transport.WithDebug(cfg.debug),
		transport.WithNonRetryable(isTokenError),
	)
	return &Client{t: t, baseURL: baseURL}
}

// Path builds an API path from a printf-style format string, URL-escaping each
// argument as a single path segment. Use it whenever a user-supplied ID is
// interpolated into a request path so that values containing "?", "#", spaces,
// or other reserved characters address the intended resource instead of being
// truncated or mangled by url.Parse. Every format verb must be %s.
//
// format is always a compile-time constant in callers, so a verb/arg mismatch
// is a programming bug — Path panics rather than let fmt.Sprintf emit a
// corrupted path (%!s(MISSING) / %!(EXTRA ...)) that would be sent to the API.
func Path(format string, ids ...string) string {
	if n := countStringVerbs(format); n != len(ids) {
		panic(fmt.Sprintf("client.Path: format %q has %d %%s verb(s) but got %d id(s)", format, n, len(ids)))
	}
	escaped := make([]any, len(ids))
	for i, id := range ids {
		escaped[i] = url.PathEscape(id)
	}
	return fmt.Sprintf(format, escaped...)
}

// countStringVerbs returns the number of %s verbs in format. It panics if the
// format contains any other verb (e.g. %d) or a dangling %, since Path only
// supports %s and a stray verb would corrupt the path.
func countStringVerbs(format string) int {
	n := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		if i+1 >= len(format) {
			panic(fmt.Sprintf("client.Path: dangling %% in format %q", format))
		}
		switch format[i+1] {
		case '%': // literal percent, not a verb
		case 's':
			n++
		default:
			panic(fmt.Sprintf("client.Path: unsupported verb %%%c in format %q (only %%s allowed)", format[i+1], format))
		}
		i++ // skip the character after %
	}
	return n
}

// newRequest is http.NewRequestWithContext with the URL in its error masked
// (an unbuildable URL is echoed back, query and all).
func newRequest(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	redact.ErrorURL(err)
	return req, err
}

func (c *Client) Get(ctx context.Context, path string, queryParams map[string]string) ([]byte, error) {
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		redact.ErrorURL(err)
		return nil, err
	}
	if len(queryParams) > 0 {
		q := u.Query()
		for k, v := range queryParams {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
	}

	req, err := newRequest(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return c.do(req)
}

func (c *Client) Post(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := newRequest(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func (c *Client) Put(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := newRequest(ctx, http.MethodPut, c.baseURL+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func (c *Client) Delete(ctx context.Context, path string) ([]byte, error) {
	req, err := newRequest(ctx, http.MethodDelete, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req)
}

func (c *Client) Patch(ctx context.Context, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	req, err := newRequest(ctx, http.MethodPatch, c.baseURL+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

// Request performs an arbitrary method against path with an optional raw JSON
// body and extra headers. It's the generic path behind the `api` escape hatch;
// typed commands use the Get/Post/Put/Delete/Patch helpers instead. A non-nil
// body sets Content-Type: application/json (overridable via headers), and the
// body is replayed on retries via the reader's GetBody.
func (c *Client) Request(ctx context.Context, method, path string, body []byte, headers map[string]string) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := newRequest(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.do(req)
}

// do sends req through the shared transport and applies this client's
// response policy: a non-2xx status is an *APIError, a rejected
// client_credentials grant is an *AuthError (any other token-request failure
// keeps its own type), and everything else (a path/
// redirect refusal, an exhausted transport-error retry budget) passes
// through as transport already classified it. It's the single chokepoint
// every request (Get/Post/Put/Patch/Delete/Request, including the `api`
// escape hatch) funnels through, so this policy lives here once rather than
// at each of the ~50 call sites that build a path.
func (c *Client) do(req *http.Request) ([]byte, error) {
	resp, err := c.t.Do(req)
	if err != nil {
		var tokErr *tokensource.TokenError
		if errors.As(err, &tokErr) {
			return nil, &AuthError{fmt.Errorf("token request failed: %w", err)}
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{
			Method:     req.Method,
			Path:       req.URL.EscapedPath(),
			StatusCode: resp.StatusCode,
			Body:       string(resp.Body),
			PriorSent:  resp.PriorSent,
		}
	}
	return resp.Body, nil
}
