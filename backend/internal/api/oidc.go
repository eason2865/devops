package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const oidcCallback = "/api/auth/oidc/callback"
const loginCookie = "devops_oidc"

type identityConfig struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	Secret   string `json:"client_secret"`
	Redirect string `json:"redirect_uri"`
	// Use the issuer's stable subject, never the mutable email or username.
	Subjects map[string]int64 `json:"subjects"`
}

type identityProvider struct {
	config identityConfig
	http   *http.Client
}

func identityFrom(dir string, host origin) (*identityProvider, error) {
	data, err := os.ReadFile(dir + "/client.json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c identityConfig
	if json.Unmarshal(data, &c) != nil || c.ClientID == "" || c.Secret == "" || !strings.HasPrefix(c.Issuer, "https://") || len(c.Subjects) == 0 {
		return nil, errors.New("invalid OIDC client configuration")
	}
	u, err := url.Parse(c.Redirect)
	if host != "" {
		if c.Redirect != "https://"+string(host)+oidcCallback {
			return nil, errors.New("OIDC callback must match the configured HTTPS origin")
		}
	} else if err != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.User != nil || u.Path != oidcCallback || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("expected a loopback OIDC callback")
	}
	for sub, id := range c.Subjects {
		if sub == "" || id <= 0 {
			return nil, errors.New("invalid OIDC subject mapping")
		}
	}
	ca, err := os.ReadFile(dir + "/ca.crt")
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid OIDC root certificates")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	return &identityProvider{c, &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (p *identityProvider) discover(ctx context.Context) (*oidc.Provider, oauth2.Config, error) {
	provider, err := oidc.NewProvider(ctx, p.config.Issuer)
	if err != nil {
		return nil, oauth2.Config{}, err
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil || !strings.HasPrefix(metadata.Keys, "https://") || !strings.HasPrefix(endpoint.AuthURL, "https://") || !strings.HasPrefix(endpoint.TokenURL, "https://") {
		return nil, oauth2.Config{}, errors.New("invalid OIDC endpoints")
	}
	return provider, oauth2.Config{ClientID: p.config.ClientID, ClientSecret: p.config.Secret, Endpoint: endpoint, Scopes: []string{oidc.ScopeOpenID}, RedirectURL: p.config.Redirect}, nil
}

func (p *identityProvider) register(m *http.ServeMux) {
	m.HandleFunc("GET /api/auth/oidc", func(w http.ResponseWriter, r *http.Request) {
		reply(w, r.Context().Value(envKey{}).(requestEnv), map[string]bool{"enabled": p != nil}, 200, nil)
	})
	m.HandleFunc("POST /api/auth/oidc", p.begin)
	m.HandleFunc("GET /api/auth/oidc/callback", p.finish)
}

func (p *identityProvider) begin(w http.ResponseWriter, r *http.Request) {
	env := r.Context().Value(envKey{}).(requestEnv)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	ctx := oidc.ClientContext(r.Context(), p.http)
	_, conf, err := p.discover(ctx)
	if err != nil {
		reply(w, env, nil, 0, Fail(503, "identity_unavailable", "统一登录暂不可用"))
		return
	}
	key, state, nonce, verifier := rand.Text(), rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	_, err = env.db.Exec(ctx, `WITH cleanup AS (DELETE FROM oidc_login WHERE expires_at<=now())
 INSERT INTO oidc_login(browser,state,nonce,verifier) VALUES($1,$2,$3,$4)`, sessionHash(loginCookie, key), state, nonce, verifier)
	if err != nil {
		reply(w, env, nil, 0, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: key, Path: oidcCallback, MaxAge: 300, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(conf.RedirectURL, "https:")})
	reply(w, env, map[string]string{"url": conf.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))}, 200, nil)
}

func (p *identityProvider) finish(w http.ResponseWriter, r *http.Request) {
	if p == nil || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	fail := func() { http.Redirect(w, r, "/home?signin=failed", http.StatusSeeOther) }
	env := r.Context().Value(envKey{}).(requestEnv)
	ctx := oidc.ClientContext(r.Context(), p.http)
	q := r.URL.Query()
	if len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || q.Has("error") {
		fail()
		return
	}
	var nonce, verifier string
	err := env.db.QueryRow(ctx, `DELETE FROM oidc_login WHERE browser=$1 AND state=$2 AND expires_at>now() RETURNING nonce,verifier`, tokenHash(r, loginCookie), q.Get("state")).Scan(&nonce, &verifier)
	if err != nil {
		fail()
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: oidcCallback, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(p.config.Redirect, "https:")})
	provider, conf, err := p.discover(ctx)
	if err != nil {
		fail()
		return
	}
	token, err := conf.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		fail()
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
	if err != nil || id.Nonce != nonce || p.config.Subjects[id.Subject] <= 0 {
		fail()
		return
	}
	var claims struct {
		Party string `json:"azp"`
	}
	if id.Claims(&claims) != nil || (len(id.Audience) > 1 || claims.Party != "") && claims.Party != conf.ClientID {
		fail()
		return
	}
	if issueSession(w, r, p.config.Subjects[id.Subject], nil) != nil {
		fail()
		return
	}
	http.Redirect(w, r, "/home", http.StatusSeeOther)
}
