// Package auth handles sign-in and session cookies.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

const (
	flowCookie = "roamly_login"
	sessionTTL = 14 * 24 * time.Hour
	googleURL  = "https://accounts.google.com"
)

type Auth struct {
	Store        *store.Store
	Secure       bool
	ClientID     string
	ClientSecret string
	RedirectURL  string

	mu       sync.Mutex
	provider *oidc.Provider
}

type ctxKey struct{}

func UserFrom(ctx context.Context) store.User { return ctx.Value(ctxKey{}).(store.User) }

func (a *Auth) GoogleEnabled() bool { return a.ClientID != "" && a.ClientSecret != "" }

// Token returns 256 random bits, safe to use in a link.
func Token() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails on supported platforms
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash is what the database keeps in place of a token.
func Hash(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

func (a *Auth) cookieName() string {
	if a.Secure {
		return "__Host-roamly_session"
	}
	return "roamly_session"
}

func (a *Auth) set(w http.ResponseWriter, name, value string, ttl time.Duration) {
	age := int(ttl.Seconds())
	if value == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: a.Secure, SameSite: http.SameSiteLaxMode})
}

// SignIn creates a session. Only a hash of the token is stored.
func (a *Auth) SignIn(w http.ResponseWriter, r *http.Request, u store.User) error {
	t := Token()
	if err := a.Store.CreateSession(r.Context(), Hash(t), u.ID, sessionTTL); err != nil {
		return err
	}
	a.set(w, a.cookieName(), t, sessionTTL)
	return nil
}

// Session returns the hash that identifies the request's session.
func (a *Auth) Session(r *http.Request) []byte {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return nil
	}
	return Hash(c.Value)
}

func (a *Auth) SignOut(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(a.cookieName()); err == nil {
		if err := a.Store.DeleteSession(r.Context(), Hash(c.Value)); err != nil {
			return err
		}
	}
	a.set(w, a.cookieName(), "", 0)
	return nil
}

// User returns the signed-in user, or store.ErrNotFound.
func (a *Auth) User(r *http.Request) (store.User, error) {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return a.Store.SessionUser(r.Context(), Hash(c.Value))
}

func WithUser(r *http.Request, u store.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
}

// google discovers the provider on first use, so an outage at Google cannot stop the server from starting.
func (a *Auth) google(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider == nil {
		p, err := oidc.NewProvider(context.WithoutCancel(ctx), googleURL)
		if err != nil {
			return nil, nil, err
		}
		a.provider = p
	}
	return a.provider, &oauth2.Config{
		ClientID: a.ClientID, ClientSecret: a.ClientSecret, RedirectURL: a.RedirectURL,
		Endpoint: a.provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}, nil
}

func (a *Auth) StartGoogle(w http.ResponseWriter, r *http.Request) error {
	_, cfg, err := a.google(r.Context())
	if err != nil {
		return err
	}
	state, nonce, verifier := Token(), Token(), oauth2.GenerateVerifier()
	a.set(w, flowCookie, state+"."+nonce+"."+verifier, 10*time.Minute)
	http.Redirect(w, r, cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
	return nil
}

var ErrLogin = errors.New("sign-in could not be verified")

func (a *Auth) FinishGoogle(w http.ResponseWriter, r *http.Request) error {
	c, err := r.Cookie(flowCookie)
	if err != nil {
		return ErrLogin
	}
	a.set(w, flowCookie, "", 0)
	state, nonce, verifier, ok := splitFlow(c.Value)
	if !ok || subtle.ConstantTimeCompare([]byte(state), []byte(r.URL.Query().Get("state"))) != 1 {
		return ErrLogin
	}
	p, cfg, err := a.google(r.Context())
	if err != nil {
		return err
	}
	tok, err := cfg.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		return ErrLogin
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return ErrLogin
	}
	id, err := p.Verifier(&oidc.Config{ClientID: a.ClientID}).Verify(r.Context(), raw)
	if err != nil || id.Nonce != nonce {
		return ErrLogin
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		Name     string `json:"name"`
	}
	if err := id.Claims(&claims); err != nil || !claims.Verified {
		return ErrLogin
	}
	u, err := a.Store.GoogleUser(r.Context(), "google:"+id.Subject, strings.ToLower(claims.Email), claims.Name)
	if err != nil {
		return err
	}
	return a.SignIn(w, r, u)
}
