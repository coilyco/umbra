// Package tokenmint resolves a value that has to be MINTED rather than read.
// Every valuesource provider reads a secret that already exists; an OAuth
// client_credentials upstream has none until one is fetched (umbra#310). A
// refresh_token client holds a consented user token in the value registry and
// mints access tokens from it, so only the first consent needs a browser.
package tokenmint

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/coilyco/umbra/pkg/valuesource"
)

// AuthStyle names how the client authenticates to the token endpoint. Basic is
// the default because RFC 6749 requires a server to support it.
const (
	AuthStyleBasic = "basic"
	AuthStylePost  = "post"
)

// Grant names the OAuth grant a client mints with. Empty means client_credentials.
const (
	GrantClientCredentials = "client_credentials"
	GrantRefreshToken      = "refresh_token"
)

// Client is one named OAuth client. The secret and the refresh token are value
// SOURCES rather than strings, so policy never carries a credential itself.
type Client struct {
	Name     string
	TokenURL string
	// ClientID or ClientIDSource, never both. A source is for a consumer whose
	// policy file may not carry the id itself.
	ClientID       string
	ClientIDSource valuesource.Source
	ClientSecret   valuesource.Source
	Scopes         []string
	AuthStyle      string
	Grant          string
	// RefreshToken is read only for GrantRefreshToken, and required there.
	RefreshToken valuesource.Source
}

// Registry mints and caches access tokens for the clients it was built with.
// It is the thing a consumer registers as the "oauth2" value provider.
type Registry struct {
	clients map[string]Client
	// secrets is the consumer's BASE registry, not the merged one: a client
	// secret is never itself an oauth2 value, so no cycle needs guarding.
	secrets map[string]valuesource.Provider
	client  *http.Client

	mu       sync.Mutex
	minted   map[string]*mintedSource
	onRotate func(client string)
}

// mintedSource is one client's live token source plus the stored credentials it
// was built with, so a rotation is noticed rather than served from a stale source.
type mintedSource struct {
	id      string
	secret  string
	refresh string
	source  oauth2.TokenSource
}

// New builds a Registry over the consumer's base value providers. A client with
// no name, token URL, or client id is refused here rather than at first call.
func New(clients []Client, secrets map[string]valuesource.Provider, httpClient *http.Client) (*Registry, error) {
	byName := make(map[string]Client, len(clients))
	for _, c := range clients {
		if err := validateClient(c); err != nil {
			return nil, err
		}
		if _, dup := byName[c.Name]; dup {
			return nil, fmt.Errorf("tokenmint: duplicate client %q", c.Name)
		}
		byName[c.Name] = c
	}
	return &Registry{
		clients: byName,
		secrets: secrets,
		client:  httpClient,
		minted:  map[string]*mintedSource{},
	}, nil
}

func validateClient(c Client) error {
	switch {
	case c.Name == "":
		return fmt.Errorf("tokenmint: client needs a name")
	case c.TokenURL == "":
		return fmt.Errorf("tokenmint: client %q needs a token URL", c.Name)
	case c.ClientID == "" && c.ClientIDSource.Provider == "":
		return fmt.Errorf("tokenmint: client %q needs a client id", c.Name)
	case c.ClientID != "" && c.ClientIDSource.Provider != "":
		return fmt.Errorf("tokenmint: client %q sets both a client id and a client-id value source", c.Name)
	case c.ClientSecret.Provider == "":
		return fmt.Errorf("tokenmint: client %q needs a client-secret value source", c.Name)
	case c.AuthStyle != "" && c.AuthStyle != AuthStyleBasic && c.AuthStyle != AuthStylePost:
		return fmt.Errorf("tokenmint: client %q auth style %q is not %s or %s", c.Name, c.AuthStyle, AuthStyleBasic, AuthStylePost)
	}
	return validateGrant(c)
}

func validateGrant(c Client) error {
	switch {
	case c.Grant != "" && c.Grant != GrantClientCredentials && c.Grant != GrantRefreshToken:
		return fmt.Errorf("tokenmint: client %q grant %q is not %s or %s", c.Name, c.Grant, GrantClientCredentials, GrantRefreshToken)
	case c.Grant == GrantRefreshToken && c.RefreshToken.Provider == "":
		return fmt.Errorf("tokenmint: client %q uses %s and needs a refresh-token value source", c.Name, GrantRefreshToken)
	case c.Grant != GrantRefreshToken && c.RefreshToken.Provider != "":
		// A refresh token beside client_credentials would be silently ignored.
		return fmt.Errorf("tokenmint: client %q sets a refresh token but its grant is not %s", c.Name, GrantRefreshToken)
	}
	return nil
}

// OnRotate's hook gets the client NAME when a refresh mint returns a new
// refresh token, leaving the stored copy stale (docs/value-providers.md).
func (r *Registry) OnRotate(fn func(client string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onRotate = fn
}

// Provider is the valuesource.Provider to register as "oauth2". Its address is
// a CLIENT NAME, so a guardfile carries no endpoint and no credential.
func (r *Registry) Provider() valuesource.Provider {
	return func(ctx context.Context, name string) (string, error) {
		return r.token(ctx, name)
	}
}

// Names lists the registered clients, for a consumer's describe surface. It
// reports names only, never an endpoint or a credential.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.clients))
	for name := range r.clients {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// token returns a currently-valid access token for the named client, minting
// one only when the cached source has none left to give.
func (r *Registry) token(ctx context.Context, name string) (string, error) {
	client, ok := r.clients[name]
	if !ok {
		return "", fmt.Errorf("tokenmint: no oauth2 client named %q (registered: %s)", name, strings.Join(r.Names(), ", "))
	}
	// Resolved on every call, so a rotated id or secret takes effect without a
	// restart. The resolve is a map read or a file read, not a network call.
	id, err := r.clientID(ctx, client)
	if err != nil {
		return "", err
	}
	secret, err := valuesource.Resolve(ctx, r.secrets, client.ClientSecret.Provider, client.ClientSecret.Address)
	if err != nil {
		return "", fmt.Errorf("tokenmint: client %q secret: %w", name, err)
	}
	var refresh string
	if client.Grant == GrantRefreshToken {
		// Per call as well, so a re-consent lands without a restart.
		if refresh, err = valuesource.Resolve(ctx, r.secrets, client.RefreshToken.Provider, client.RefreshToken.Address); err != nil {
			return "", fmt.Errorf("tokenmint: client %q refresh token: %w", name, err)
		}
		if refresh == "" {
			return "", fmt.Errorf("tokenmint: client %q has an empty stored refresh token", name)
		}
	}
	client.ClientID = id
	source := r.sourceFor(ctx, client, secret, refresh)
	token, err := source.Token()
	if err != nil {
		// Names the endpoint, never the credential: an operator needs to know
		// where the mint failed and the secret must not reach a log.
		return "", fmt.Errorf("tokenmint: client %q could not mint a token at %s: %w", name, client.TokenURL, redactTokenError(err))
	}
	if token.AccessToken == "" {
		return "", fmt.Errorf("tokenmint: client %q got an empty access token from %s", name, client.TokenURL)
	}
	return token.AccessToken, nil
}

func (r *Registry) clientID(ctx context.Context, client Client) (string, error) {
	if client.ClientIDSource.Provider == "" {
		return client.ClientID, nil
	}
	id, err := valuesource.Resolve(ctx, r.secrets, client.ClientIDSource.Provider, client.ClientIDSource.Address)
	if err != nil {
		return "", fmt.Errorf("tokenmint: client %q client id: %w", client.Name, err)
	}
	if id == "" {
		return "", fmt.Errorf("tokenmint: client %q has an empty client id", client.Name)
	}
	return id, nil
}

// sourceFor returns the cached token source, rebuilding it on a rotated
// id or secret. The lock is held across the build so first calls do not stampede.
func (r *Registry) sourceFor(ctx context.Context, client Client, secret, refresh string) oauth2.TokenSource {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cached, ok := r.minted[client.Name]; ok && cached.id == client.ClientID && cached.secret == secret && cached.refresh == refresh {
		return cached.source
	}
	// Both TokenSources wrap ReuseTokenSource, so caching, expiry skew, and
	// serialized renewal are the library's rather than a mutex here.
	var source oauth2.TokenSource
	if client.Grant == GrantRefreshToken {
		cfg := oauth2.Config{
			ClientID:     client.ClientID,
			ClientSecret: secret,
			Endpoint:     oauth2.Endpoint{TokenURL: client.TokenURL, AuthStyle: authStyle(client.AuthStyle)},
			Scopes:       client.Scopes,
		}
		// The library carries a rotated refresh token forward in memory, and
		// keeps the old one when the server returns none (RFC 6749 6).
		inner := cfg.TokenSource(r.mintContext(ctx), &oauth2.Token{RefreshToken: refresh})
		source = &rotationWatch{inner: inner, client: client.Name, current: refresh, onRotate: r.onRotate}
	} else {
		cfg := clientcredentials.Config{
			ClientID:     client.ClientID,
			ClientSecret: secret,
			TokenURL:     client.TokenURL,
			Scopes:       client.Scopes,
			AuthStyle:    authStyle(client.AuthStyle),
		}
		source = cfg.TokenSource(r.mintContext(ctx))
	}
	r.minted[client.Name] = &mintedSource{id: client.ClientID, secret: secret, refresh: refresh, source: source}
	return source
}

// rotationWatch reports, by client name only, each time the server hands back
// a refresh token other than the one in use.
type rotationWatch struct {
	inner    oauth2.TokenSource
	client   string
	onRotate func(client string)

	mu      sync.Mutex
	current string
}

func (w *rotationWatch) Token() (*oauth2.Token, error) {
	tok, err := w.inner.Token()
	if err != nil || tok.RefreshToken == "" {
		return tok, err
	}
	w.mu.Lock()
	rotated := tok.RefreshToken != w.current
	w.current = tok.RefreshToken
	w.mu.Unlock()
	if rotated && w.onRotate != nil {
		w.onRotate(w.client)
	}
	return tok, nil
}

// mintContext carries the consumer's HTTP client into the mint, so a token
// endpoint is reached through the same bounded transport as everything else.
func (r *Registry) mintContext(ctx context.Context) context.Context {
	if r.client == nil {
		return ctx
	}
	return context.WithValue(ctx, oauth2.HTTPClient, r.client)
}

func authStyle(style string) oauth2.AuthStyle {
	if style == AuthStylePost {
		return oauth2.AuthStyleInParams
	}
	return oauth2.AuthStyleInHeader
}

// maxTokenErrorBytes bounds what an upstream's failure body can add to an
// error, so a server returning a page cannot flood a log through this path.
const maxTokenErrorBytes = 512

// redactTokenError bounds the upstream's own message. An OAuth error body is a
// short `{"error":"invalid_client"}`, and anything longer is not a reason.
func redactTokenError(err error) error {
	msg := err.Error()
	if len(msg) <= maxTokenErrorBytes {
		return err
	}
	return fmt.Errorf("%s... (%d bytes truncated)", msg[:maxTokenErrorBytes], len(msg)-maxTokenErrorBytes)
}
