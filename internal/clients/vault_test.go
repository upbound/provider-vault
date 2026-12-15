/*
Copyright 2021 Upbound Inc.
*/

package clients

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/test"
	"github.com/crossplane/upjet/v2/pkg/terraform"
	"github.com/google/go-cmp/cmp"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	tfsdk "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/vault/api"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	tfvaultschema "github.com/hashicorp/terraform-provider-vault/schema"
	tfvault "github.com/hashicorp/terraform-provider-vault/vault"

	namespacedv1beta1 "github.com/upbound/provider-vault/v4/apis/namespaced/v1beta1"
)

// testAddress is the Vault address these tests hand to the ProviderConfig. It
// is never dialed: TestSetProviderConfiguration only inspects the map that is
// built from it.
const testAddress = "http://vault:8200"

// trueAsString is what the Terraform provider compares add_address_to_env
// against, and what these tests put in a boolean environment variable.
const trueAsString = "true"

func ptr[T any](v T) *T { return &v }

// TestSetProviderConfiguration pins which ProviderConfig fields reach the
// Terraform provider. Writing a key at all suppresses that field's fallback
// chain in the Terraform provider, which is its environment variable and then
// its documented default, so a field the user left unset must leave the key
// absent rather than write its zero value.
func TestSetProviderConfiguration(t *testing.T) {
	cases := map[string]struct {
		spec namespacedv1beta1.ProviderConfigSpec
		want terraform.ProviderConfiguration
	}{
		"unset booleans stay absent": {
			spec: namespacedv1beta1.ProviderConfigSpec{Address: testAddress},
			want: terraform.ProviderConfiguration{
				keyAddress:            testAddress,
				keyMaxLeaseTTLSeconds: 0,
				keyMaxRetries:         0,
				keyMaxRetriesCcc:      0,
			},
		},
		"explicit false is written, not treated as unset": {
			spec: namespacedv1beta1.ProviderConfigSpec{
				Address:               testAddress,
				SkipTLSVerify:         ptr(false),
				SkipChildToken:        ptr(false),
				SkipGetVaultVersion:   ptr(false),
				SetNamespaceFromToken: ptr(false),
			},
			want: terraform.ProviderConfiguration{
				keyAddress:               testAddress,
				keyMaxLeaseTTLSeconds:    0,
				keyMaxRetries:            0,
				keyMaxRetriesCcc:         0,
				keySkipTLSVerify:         false,
				keySkipChildToken:        false,
				keySkipGetVaultVersion:   false,
				keySetNamespaceFromToken: false,
			},
		},
		"explicit true is written": {
			spec: namespacedv1beta1.ProviderConfigSpec{
				Address:               testAddress,
				SkipTLSVerify:         ptr(true),
				SkipChildToken:        ptr(true),
				SkipGetVaultVersion:   ptr(true),
				SetNamespaceFromToken: ptr(true),
			},
			want: terraform.ProviderConfiguration{
				keyAddress:               testAddress,
				keyMaxLeaseTTLSeconds:    0,
				keyMaxRetries:            0,
				keyMaxRetriesCcc:         0,
				keySkipTLSVerify:         true,
				keySkipChildToken:        true,
				keySkipGetVaultVersion:   true,
				keySetNamespaceFromToken: true,
			},
		},
		// The Terraform provider declares add_address_to_env as a string and
		// compares it against "true", so a Go bool arrives as "1" or "0" and
		// never matches. See TestAddAddressToEnvNeedsAString.
		"addAddressToEnv is written as a string": {
			spec: namespacedv1beta1.ProviderConfigSpec{
				Address:         testAddress,
				AddAddressToEnv: ptr(true),
			},
			want: terraform.ProviderConfiguration{
				keyAddress:            testAddress,
				keyMaxLeaseTTLSeconds: 0,
				keyMaxRetries:         0,
				keyMaxRetriesCcc:      0,
				keyAddAddressToEnv:    trueAsString,
			},
		},
		// The Terraform provider declares headers as a list of blocks, and
		// the SDK panics on anything but maps and slices. See
		// TestHeadersReachTheProvider.
		"headers are written as a single element list": {
			spec: namespacedv1beta1.ProviderConfigSpec{
				Address: testAddress,
				Headers: namespacedv1beta1.ProviderHeaders{Name: "X-Vault-Request", Value: trueAsString},
			},
			want: terraform.ProviderConfiguration{
				keyAddress:            testAddress,
				keyMaxLeaseTTLSeconds: 0,
				keyMaxRetries:         0,
				keyMaxRetriesCcc:      0,
				keyHeaders:            []any{map[string]any{"name": "X-Vault-Request", "value": trueAsString}},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ps := terraform.Setup{}
			setProviderConfiguration(&tc.spec, &ps)
			if diff := cmp.Diff(tc.want, ps.Configuration); diff != "" {
				t.Errorf("setProviderConfiguration() -want +got:\n%s", diff)
			}
		})
	}
}

// TestAddAddressToEnvNeedsAString is why setProviderConfiguration formats
// add_address_to_env rather than passing the bool through. The Terraform
// provider declares that field as schema.TypeString and reads it as
// d.Get(...).(string) == "true", and SDKv2 coerces a Go bool to "1" or "0", so
// a bool can never switch it on.
func TestAddAddressToEnvNeedsAString(t *testing.T) {
	cases := map[string]struct {
		value any
		want  string
	}{
		"bool true becomes 1, which never matches": {value: true, want: "1"},
		"bool false becomes 0":                     {value: false, want: "0"},
		"string true survives":                     {value: trueAsString, want: trueAsString},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var got any
			p := schema.Provider{
				Schema: map[string]*schema.Schema{
					keyAddAddressToEnv: {Type: schema.TypeString, Optional: true},
				},
				ConfigureContextFunc: func(_ context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
					got = d.Get(keyAddAddressToEnv)
					return nil, nil
				},
			}
			if d := p.Configure(context.Background(), &tfsdk.ResourceConfig{
				Config: map[string]any{keyAddAddressToEnv: tc.value},
			}); d.HasError() {
				t.Fatalf("Configure() diagnostics = %v", d)
			}
			if got != tc.want {
				t.Errorf("d.Get(%q) = %#v, want %#v", keyAddAddressToEnv, got, tc.want)
			}
		})
	}
}

// TestConfigureNoForkVaultClient exercises the path a running provider takes:
// a ProviderConfig spec becomes ps.Configuration, which schema.Provider.Configure
// consumes without a terraform plan/apply cycle. That is where boolean provider
// config fields were being dropped, so it needs a real Vault to be meaningful.
//
// Set VAULT_ADDR and VAULT_TOKEN to run it, for example:
//
//	docker run -d -p 8200:8200 -e VAULT_DEV_ROOT_TOKEN_ID=root hashicorp/vault
//	VAULT_ADDR=http://127.0.0.1:8200 VAULT_TOKEN=root go test ./internal/clients/...
func TestConfigureNoForkVaultClient(t *testing.T) {
	addr, token := os.Getenv("VAULT_ADDR"), os.Getenv("VAULT_TOKEN")
	if addr == "" || token == "" {
		t.Skip("VAULT_ADDR and VAULT_TOKEN must be set to run this test")
	}

	cases := map[string]struct {
		spec namespacedv1beta1.ProviderConfigSpec
		// env sets TERRAFORM_VAULT_SKIP_CHILD_TOKEN for the subtest when
		// non-empty. Subtests must not run in parallel because of it.
		env            string
		wantChildToken bool
	}{
		"skipChildToken unset: an ephemeral child token is minted": {
			spec:           namespacedv1beta1.ProviderConfigSpec{Address: addr},
			wantChildToken: true,
		},
		"skipChildToken true: the supplied token is used as-is": {
			spec:           namespacedv1beta1.ProviderConfigSpec{Address: addr, SkipChildToken: ptr(true)},
			wantChildToken: false,
		},
		"skipChildToken false: the field wins over the environment": {
			spec:           namespacedv1beta1.ProviderConfigSpec{Address: addr, SkipChildToken: ptr(false)},
			env:            trueAsString,
			wantChildToken: true,
		},
		// Only reachable because an unset field leaves the key absent. A
		// written false would shadow the environment variable entirely.
		"skipChildToken unset: the environment variable applies": {
			spec:           namespacedv1beta1.ProviderConfigSpec{Address: addr},
			env:            trueAsString,
			wantChildToken: false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("TERRAFORM_VAULT_SKIP_CHILD_TOKEN", tc.env)
			}

			ps := terraform.Setup{}
			setProviderConfiguration(&tc.spec, &ps)
			ps.Configuration[keyToken] = token

			// non-pointer, matching how TerraformSetupBuilder calls it
			p := *tfvaultschema.NewProvider(tfvault.Provider()).SchemaProvider()
			if err := configureNoForkVaultClient(context.Background(), &ps, p); err != nil {
				t.Fatalf("configureNoForkVaultClient() error = %v", err)
			}

			effective := effectiveToken(t, ps)
			if gotChild := effective != token; gotChild != tc.wantChildToken {
				t.Errorf("child token minted = %v, want %v", gotChild, tc.wantChildToken)
			}
		})
	}
}

// effectiveToken reads the token the configured provider actually ended up
// using. ps.Meta holds the Terraform provider's *ProviderMeta, which lives in
// an internal package we cannot name, so match on its method set instead.
func effectiveToken(t *testing.T, ps terraform.Setup) string {
	t.Helper()

	meta, ok := ps.Meta.(interface {
		GetClient() (*api.Client, error)
	})
	if !ok {
		t.Fatalf("ps.Meta does not expose GetClient(), got %T", ps.Meta)
	}

	client, err := meta.GetClient()
	if err != nil {
		t.Fatalf("GetClient() error = %v", err)
	}
	return client.Token()
}

// tokenServer answers auth/token/lookup-self like Vault: with the TTL in
// seconds for the tokens it knows, permission denied for every other token,
// and an internal error for the tokens marked as failing.
type tokenServer struct {
	*httptest.Server
	mu      sync.Mutex
	ttls    map[string]int
	failing map[string]bool
}

func newTokenServer(ttls map[string]int) *tokenServer {
	s := &tokenServer{ttls: ttls, failing: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/auth/token/lookup-self" {
			http.Error(w, r.URL.Path, http.StatusNotFound)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		token := r.Header.Get("X-Vault-Token")
		if s.failing[token] {
			http.Error(w, `{"errors":["internal error"]}`, http.StatusInternalServerError)
			return
		}
		ttl, ok := s.ttls[token]
		if !ok {
			http.Error(w, `{"errors":["permission denied"]}`, http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"data":{"ttl":%d}}`, ttl)
	}))
	return s
}

func (s *tokenServer) revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.ttls, token)
}

func (s *tokenServer) fail(token string, failing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing[token] = failing
}

// fakeVault counts the logins of loginProvider. A login waits for gate when it
// is set, so that a test can hold concurrent reconciles inside it.
type fakeVault struct {
	address string
	gate    chan struct{}
	mu      sync.Mutex
	logins  []string
}

func (v *fakeVault) login() string {
	if v.gate != nil {
		<-v.gate
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	token := fmt.Sprintf("login-%d", len(v.logins)+1)
	v.logins = append(v.logins, token)
	return token
}

func (v *fakeVault) loginCount() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.logins)
}

// lazyMeta authenticates on the first GetClient call, like the Terraform
// provider's ProviderMeta: a configuration with an auth_login block logs in
// and gets a fresh token, a configuration with a token uses it as is, and
// either way the token is looked up, which fails when Vault refuses it.
type lazyMeta struct {
	vault *fakeVault
	token string
	jwt   bool

	once   sync.Once
	client *api.Client
	err    error
}

func (m *lazyMeta) GetClient() (*api.Client, error) {
	m.once.Do(func() {
		token := m.token
		if m.jwt {
			token = m.vault.login()
		}
		cfg := api.DefaultConfig()
		cfg.Address = m.vault.address
		cfg.MaxRetries = 0
		c, err := api.NewClient(cfg)
		if err != nil {
			m.err = err
			return
		}
		c.SetToken(token)
		if _, err := c.Auth().Token().LookupSelf(); err != nil {
			m.err = fmt.Errorf("failed to lookup token, err=%w", err)
			return
		}
		m.client = c
	})
	return m.client, m.err
}

// loginProvider mimics the Terraform provider's Configure, which only keeps
// the configuration and makes no request to Vault.
func loginProvider(v *fakeVault) schema.Provider {
	return schema.Provider{
		Schema: tfvault.Provider().Schema,
		ConfigureContextFunc: func(_ context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
			_, jwt := d.GetOk(keyAuthLoginJWT)
			token, _ := d.Get(keyToken).(string)
			return &lazyMeta{vault: v, token: token, jwt: jwt}, nil
		},
	}
}

const (
	readerRole  = "reader"
	writerRole  = "writer"
	firstLogin  = "login-1"
	secondLogin = "login-2"
	thirdLogin  = "login-3"
	fourthLogin = "login-4"
	// jwtAuth names the JWT auth method, its mount and its jwt field.
	jwtAuth = "jwt"
)

func jwtConfiguration(role string) terraform.ProviderConfiguration {
	return terraform.ProviderConfiguration{
		keyAddress:      testAddress,
		keyAuthLoginJWT: []any{map[string]any{jwtAuth: "sa-token", "mount": "kubernetes", "role": role}},
	}
}

// useTokenCache gives the test an empty token cache of the given size and a
// clock it controls, and restores both afterwards.
func useTokenCache(t *testing.T, size int) *time.Time {
	t.Helper()
	clock := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	tokens = newTokenCache(size)
	t.Cleanup(func() {
		now = time.Now
		tokens = newTokenCache(tokenCacheSize)
	})
	return &clock
}

func configureFn(t *testing.T, p schema.Provider) func(terraform.ProviderConfiguration) terraform.Setup {
	return func(cfg terraform.ProviderConfiguration) terraform.Setup {
		t.Helper()
		got, err := configureWithCachedToken(context.Background(), terraform.Setup{Configuration: cfg}, p)
		if err != nil {
			t.Fatalf("configureWithCachedToken() error = %v", err)
		}
		return got
	}
}

// TestConfigureWithCachedToken pins the token lifecycle across reconciles:
// one login per configuration while its token is valid, a new login when the
// token nears expiry, and no sharing between configurations.
func TestConfigureWithCachedToken(t *testing.T) {
	server := newTokenServer(map[string]int{firstLogin: 1200, secondLogin: 1200, thirdLogin: 0, fourthLogin: 1200})
	defer server.Close()
	clock := useTokenCache(t, tokenCacheSize)
	base := *clock

	vault := &fakeVault{address: server.URL}
	configure := configureFn(t, loginProvider(vault))

	first := configure(jwtConfiguration(readerRole))
	second := configure(jwtConfiguration(readerRole))
	if diff := cmp.Diff([]string{firstLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins after two reconciles of one configuration: -want +got:\n%s", diff)
	}
	if got := effectiveToken(t, second); got != firstLogin {
		t.Errorf("second reconcile uses token %q, want the first login's", got)
	}
	if _, ok := second.Configuration[keyAuthLoginJWT]; ok {
		t.Errorf("second reconcile still carries %s", keyAuthLoginJWT)
	}
	if second.Configuration[keySkipChildToken] != true || second.Configuration[keyToken] != firstLogin {
		t.Errorf("second reconcile configuration = %v, want the cached token with skip_child_token", second.Configuration)
	}
	if first.Configuration[keyToken] != nil {
		t.Errorf("first reconcile configuration gained a token: %v", first.Configuration[keyToken])
	}

	configure(jwtConfiguration(writerRole))
	if diff := cmp.Diff([]string{firstLogin, secondLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins after a different configuration: -want +got:\n%s", diff)
	}

	*clock = base.Add(1200*time.Second - tokenRefreshMargin)
	configure(jwtConfiguration(readerRole))
	if diff := cmp.Diff([]string{firstLogin, secondLogin, thirdLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins once the token nears expiry: -want +got:\n%s", diff)
	}

	// login-3 reports no TTL, so it is reused for a bounded time only.
	*clock = clock.Add(tokenReuseWithoutTTL - tokenRefreshMargin - time.Second)
	if got := effectiveToken(t, configure(jwtConfiguration(readerRole))); got != thirdLogin {
		t.Errorf("token without TTL not reused within the bound, got %q", got)
	}
	*clock = clock.Add(time.Second)
	configure(jwtConfiguration(readerRole))
	if diff := cmp.Diff([]string{firstLogin, secondLogin, thirdLogin, fourthLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins once the bound passes: -want +got:\n%s", diff)
	}
}

// TestConfigureWithCachedTokenRefused revokes the cached token and expects the
// next reconcile to notice it at setup, drop the entry and log in again,
// while an error other than a refusal keeps the entry.
func TestConfigureWithCachedTokenRefused(t *testing.T) {
	server := newTokenServer(map[string]int{firstLogin: 1200, secondLogin: 1200})
	defer server.Close()
	useTokenCache(t, tokenCacheSize)

	vault := &fakeVault{address: server.URL}
	p := loginProvider(vault)
	configure := configureFn(t, p)
	key, err := configurationKey(jwtConfiguration(readerRole))
	if err != nil {
		t.Fatal(err)
	}

	configure(jwtConfiguration(readerRole))

	server.fail(firstLogin, true)
	if _, err := configureWithCachedToken(context.Background(), terraform.Setup{Configuration: jwtConfiguration(readerRole)}, p); err == nil {
		t.Error("configureWithCachedToken() succeeded while Vault fails the lookup")
	}
	if got, _ := tokens.get(key); got != firstLogin {
		t.Errorf("cached token after a failed lookup = %q, want it kept", got)
	}
	server.fail(firstLogin, false)

	server.revoke(firstLogin)
	if got := effectiveToken(t, configure(jwtConfiguration(readerRole))); got != secondLogin {
		t.Errorf("refused token not replaced by a new login, got %q", got)
	}
	if got, _ := tokens.get(key); got != secondLogin {
		t.Errorf("cached token after the refusal = %q, want the new login", got)
	}
	if diff := cmp.Diff([]string{firstLogin, secondLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins: -want +got:\n%s", diff)
	}
}

// TestConfigureWithCachedTokenConcurrentMiss starts many reconciles of one
// configuration on an empty cache and holds them inside the login. They must
// share one login and end up with the same token.
func TestConfigureWithCachedTokenConcurrentMiss(t *testing.T) {
	server := newTokenServer(map[string]int{firstLogin: 1200})
	defer server.Close()
	useTokenCache(t, tokenCacheSize)

	vault := &fakeVault{address: server.URL, gate: make(chan struct{})}
	p := loginProvider(vault)

	const reconciles = 30
	var wg sync.WaitGroup
	got := make([]string, reconciles)
	errs := make([]error, reconciles)
	for i := range reconciles {
		wg.Go(func() {
			ps, err := configureWithCachedToken(context.Background(), terraform.Setup{Configuration: jwtConfiguration(readerRole)}, p)
			if err != nil {
				errs[i] = err
				return
			}
			c, err := ps.Meta.(*lazyMeta).GetClient()
			if err != nil {
				errs[i] = err
				return
			}
			got[i] = c.Token()
		})
	}
	time.Sleep(100 * time.Millisecond)
	close(vault.gate)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("reconcile %d: %v", i, err)
		}
	}
	if diff := cmp.Diff([]string{firstLogin}, vault.loginCount()); diff != "" {
		t.Errorf("logins of %d concurrent reconciles: -want +got:\n%s", reconciles, diff)
	}
	for i, tok := range got {
		if tok != firstLogin {
			t.Errorf("reconcile %d uses token %q, want %q", i, tok, firstLogin)
		}
	}
}

// TestTokenCacheBound fills a cache of two with three configurations: the
// least recently used one is forgotten and logs in again, the others do not.
func TestTokenCacheBound(t *testing.T) {
	ttls := map[string]int{}
	for i := 1; i <= 4; i++ {
		ttls[fmt.Sprintf("login-%d", i)] = 1200
	}
	server := newTokenServer(ttls)
	defer server.Close()
	useTokenCache(t, 2)

	vault := &fakeVault{address: server.URL}
	configure := configureFn(t, loginProvider(vault))

	configure(jwtConfiguration("a"))
	configure(jwtConfiguration("b"))
	configure(jwtConfiguration("a"))
	configure(jwtConfiguration("c"))
	if got := tokens.len(); got != 2 {
		t.Errorf("cache holds %d entries, want 2", got)
	}
	configure(jwtConfiguration("a"))
	configure(jwtConfiguration("c"))
	configure(jwtConfiguration("b"))
	want := []string{firstLogin, secondLogin, thirdLogin, fourthLogin}
	if diff := cmp.Diff(want, vault.loginCount()); diff != "" {
		t.Errorf("logins: -want +got:\n%s", diff)
	}
}

// TestTokenCacheDropKeepsNewerToken checks that a reconcile which saw an old
// token refused does not drop the token another reconcile has just cached.
func TestTokenCacheDropKeepsNewerToken(t *testing.T) {
	useTokenCache(t, tokenCacheSize)
	tokens.put("k", "new", now().Add(time.Hour))
	tokens.drop("k", "old")
	if got, ok := tokens.get("k"); !ok || got != "new" {
		t.Errorf("get() = %q, %v after dropping an older token, want the newer one", got, ok)
	}
	tokens.drop("k", "new")
	if _, ok := tokens.get("k"); ok {
		t.Error("token still cached after it was dropped")
	}
}

// TestConfigureWithCachedTokenAgainstVault counts the tokens that reconciles
// create on a real Vault with a real auth_login, userpass and JWT, the latter
// being what a ProviderConfig with the Kubernetes credentials source uses. It
// enables both auth methods, so give it a dev server's root token, see
// TestConfigureNoForkVaultClient.
func TestConfigureWithCachedTokenAgainstVault(t *testing.T) {
	addr, token := os.Getenv("VAULT_ADDR"), os.Getenv("VAULT_TOKEN")
	if addr == "" || token == "" {
		t.Skip("VAULT_ADDR and VAULT_TOKEN must be set to run this test")
	}
	cfg := api.DefaultConfig()
	cfg.Address = addr
	root, err := api.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	root.SetToken(token)

	// The default policy cannot create the child token, so give the logins a
	// policy that can.
	if err := root.Sys().PutPolicy("provider", `path "auth/token/create" { capabilities = ["update"] }`); err != nil {
		t.Fatalf("cannot write the policy: %v", err)
	}
	logins := map[string]terraform.ProviderConfiguration{
		"userpass": userpassLogin(t, root),
		jwtAuth:    jwtLogin(t, root),
	}
	for name, login := range logins {
		t.Run(name, func(t *testing.T) {
			useTokenCache(t, tokenCacheSize)
			now = time.Now
			configuration := func() terraform.ProviderConfiguration {
				ps := terraform.Setup{}
				setProviderConfiguration(&namespacedv1beta1.ProviderConfigSpec{Address: addr}, &ps)
				maps.Copy(ps.Configuration, login)
				return ps.Configuration
			}
			// Built once and copied per reconcile, as TerraformSetupBuilder does.
			base := tfvaultschema.NewProvider(tfvault.Provider()).SchemaProvider()
			newProvider := func() schema.Provider { return *base }
			reconcile := func() string {
				t.Helper()
				got, err := configureWithCachedToken(context.Background(), terraform.Setup{Configuration: configuration()}, newProvider())
				if err != nil {
					t.Fatalf("configureWithCachedToken() error = %v", err)
				}
				return effectiveToken(t, got)
			}

			const reconciles = 10
			before := countAccessors(t, root)
			for range reconciles {
				ps := terraform.Setup{Configuration: configuration()}
				if err := configureNoForkVaultClient(context.Background(), &ps, newProvider()); err != nil {
					t.Fatal(err)
				}
				effectiveToken(t, ps)
			}
			uncached := countAccessors(t, root) - before
			t.Logf("%d reconciles without the cache created %d tokens", reconciles, uncached)
			if uncached != 2*reconciles {
				t.Errorf("%d reconciles without the cache created %d tokens, want %d", reconciles, uncached, 2*reconciles)
			}

			before = countAccessors(t, root)
			first := reconcile()
			for range reconciles - 1 {
				if got := reconcile(); got != first {
					t.Errorf("reconcile used token %q, want the cached %q", got, first)
				}
			}
			cached := countAccessors(t, root) - before
			t.Logf("%d reconciles with the cache created %d tokens", reconciles, cached)
			if cached != 2 {
				t.Errorf("%d reconciles with the cache created %d tokens, want 2 (login and child token)", reconciles, cached)
			}

			if err := root.Auth().Token().RevokeTree(first); err != nil {
				t.Fatalf("cannot revoke the cached token: %v", err)
			}
			before = countAccessors(t, root)
			replaced := reconcile()
			if replaced == first {
				t.Error("revoked token still in use")
			}
			if got := reconcile(); got != replaced {
				t.Errorf("token after the revocation %q not reused, got %q", replaced, got)
			}
			t.Logf("2 reconciles after revoking the cached token created %d tokens", countAccessors(t, root)-before)

			tokens = newTokenCache(tokenCacheSize)
			before = countAccessors(t, root)
			var wg sync.WaitGroup
			for range 30 {
				wg.Go(func() {
					if _, err := configureWithCachedToken(context.Background(), terraform.Setup{Configuration: configuration()}, newProvider()); err != nil {
						t.Errorf("configureWithCachedToken() error = %v", err)
					}
				})
			}
			wg.Wait()
			concurrent := countAccessors(t, root) - before
			t.Logf("30 concurrent reconciles on an empty cache created %d tokens", concurrent)
			if concurrent != 2 {
				t.Errorf("30 concurrent reconciles on an empty cache created %d tokens, want 2", concurrent)
			}
		})
	}
}

func countAccessors(t *testing.T, root *api.Client) int {
	t.Helper()
	s, err := root.Logical().List("auth/token/accessors")
	if err != nil {
		t.Fatalf("cannot list token accessors: %v", err)
	}
	keys, _ := s.Data["keys"].([]any)
	return len(keys)
}

func enableAuth(t *testing.T, root *api.Client, mount string) {
	t.Helper()
	if err := root.Sys().EnableAuthWithOptions(mount, &api.EnableAuthOptions{Type: mount}); err != nil && !strings.Contains(err.Error(), "path is already in use") {
		t.Fatalf("cannot enable %s auth: %v", mount, err)
	}
}

func writeVault(t *testing.T, root *api.Client, path string, data map[string]any) {
	t.Helper()
	if _, err := root.Logical().Write(path, data); err != nil {
		t.Fatalf("cannot write %s: %v", path, err)
	}
}

func userpassLogin(t *testing.T, root *api.Client) terraform.ProviderConfiguration {
	enableAuth(t, root, "userpass")
	writeVault(t, root, "auth/userpass/users/provider", map[string]any{"password": "secret", "token_ttl": "1h", "token_policies": "provider"})
	return terraform.ProviderConfiguration{
		keyAuthLoginUserpass: []any{map[string]any{"username": "provider", "password": "secret"}},
	}
}

// jwtLogin configures JWT auth with a key of its own and returns an
// auth_login_jwt block like the one kubernetesAuth builds from the service
// account token.
func jwtLogin(t *testing.T, root *api.Client) terraform.ProviderConfiguration {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	enableAuth(t, root, jwtAuth)
	writeVault(t, root, "auth/jwt/config", map[string]any{"jwt_validation_pubkeys": []string{pub}})
	writeVault(t, root, "auth/jwt/role/provider", map[string]any{
		"role_type": jwtAuth, "user_claim": "sub", "bound_audiences": []string{"vault"}, "token_ttl": "1h",
		"token_policies": "provider",
	})

	enc := base64.RawURLEncoding
	claims := fmt.Sprintf(`{"sub":"system:serviceaccount:crossplane-system:provider-vault","aud":"vault","iat":%d,"exp":%d}`,
		time.Now().Unix(), time.Now().Add(time.Hour).Unix())
	signed := enc.EncodeToString([]byte(`{"alg":"ES256","typ":"JWT"}`)) + "." + enc.EncodeToString([]byte(claims))
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return terraform.ProviderConfiguration{
		keyAuthLoginJWT: []any{map[string]string{jwtAuth: signed + "." + enc.EncodeToString(sig), "mount": jwtAuth, "role": "provider"}},
	}
}

// TestHeadersReachTheProvider feeds the headers block through the Terraform
// provider's own schema for it, which is a list of {name, value} blocks. The
// SDK walks the raw config with reflection and panics on a Go struct, which is
// what setProviderConfiguration used to write.
func TestHeadersReachTheProvider(t *testing.T) {
	var got any
	p := schema.Provider{
		Schema: map[string]*schema.Schema{keyHeaders: tfvault.Provider().Schema[keyHeaders]},
		ConfigureContextFunc: func(_ context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
			got = d.Get(keyHeaders)
			return nil, nil
		},
	}

	ps := terraform.Setup{}
	setProviderConfiguration(&namespacedv1beta1.ProviderConfigSpec{
		Address: testAddress,
		Headers: namespacedv1beta1.ProviderHeaders{Name: "X-Vault-Request", Value: trueAsString},
	}, &ps)

	if d := p.Configure(context.Background(), &tfsdk.ResourceConfig{
		Config: map[string]any{keyHeaders: ps.Configuration[keyHeaders]},
	}); d.HasError() {
		t.Fatalf("Configure() diagnostics = %v", d)
	}
	want := []any{map[string]any{"name": "X-Vault-Request", "value": trueAsString}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("d.Get(%q) -want +got:\n%s", keyHeaders, diff)
	}
}

// TestCredentialKeysMatchProviderSchema pins the keys forwarded from the
// credentials JSON against the Terraform provider's schema, so a renamed or
// mistyped key cannot be dropped silently, and every auth_login block the
// Terraform provider knows can be used.
func TestCredentialKeysMatchProviderSchema(t *testing.T) {
	s := tfvault.Provider().Schema
	for _, key := range slices.Concat(credsKeys, authKeys) {
		if _, ok := s[key]; !ok {
			t.Errorf("%q is forwarded but is not a Terraform provider field", key)
		}
	}
	for key := range s {
		if strings.HasPrefix(key, keyAuthLogin) && !slices.Contains(authKeys, key) {
			t.Errorf("Terraform provider auth field %q is not forwarded", key)
		}
	}
}

// TestCommonCredentialsAuthForwardsAuthBlocks checks that a credentials
// Secret with a token and an auth method block reaches ps.Configuration under
// the Terraform provider's keys, with the block wrapped as a list.
func TestCommonCredentialsAuthForwardsAuthBlocks(t *testing.T) {
	creds := []byte(`{"token_name":"tn","auth_login_userpass":{"username":"u","password":"p"},"auth_login_token_file":{"filename":"/tmp/t"}}`)
	kube := &test.MockClient{
		MockGet: test.NewMockGetFn(nil, func(obj client.Object) error {
			if s, ok := obj.(*corev1.Secret); ok {
				s.Data = map[string][]byte{"creds": creds}
			}
			return nil
		}),
	}
	spec := &namespacedv1beta1.ProviderConfigSpec{
		Address: testAddress,
		Credentials: namespacedv1beta1.ProviderCredentials{
			Source: xpv2.CredentialsSourceSecret,
			CommonCredentialSelectors: xpv2.CommonCredentialSelectors{
				SecretRef: &xpv2.SecretKeySelector{
					SecretReference: xpv2.SecretReference{Name: "vault-creds", Namespace: "crossplane-system"},
					Key:             "creds",
				},
			},
		},
	}

	ps := terraform.Setup{Configuration: terraform.ProviderConfiguration{}}
	if err := commonCredentialsAuth(context.Background(), kube, spec, &ps); err != nil {
		t.Fatalf("commonCredentialsAuth() error = %v", err)
	}
	want := terraform.ProviderConfiguration{
		keyTokenName:          "tn",
		keyAuthLoginUserpass:  []any{map[string]any{"username": "u", "password": "p"}},
		keyAuthLoginTokenFile: []any{map[string]any{"filename": "/tmp/t"}},
	}
	if diff := cmp.Diff(want, ps.Configuration); diff != "" {
		t.Errorf("commonCredentialsAuth() -want +got:\n%s", diff)
	}
}
