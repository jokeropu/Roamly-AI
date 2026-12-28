package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

const secret = "tulip orbit canal"

type fields map[string]string

func browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 20 * time.Second}
}

func (a *app) signUp(email string) *http.Client {
	a.Helper()
	c := browser()
	a.do(c, "POST", "/api/auth/signup", fields{"name": "Asha", "email": email, "password": secret}, 201, nil)
	return c
}

// token reads the newest link for an address from the local mailbox.
func (a *app) token(email, purpose string) string {
	a.Helper()
	var out struct{ Emails []struct{ Link string } }
	a.do(browser(), "GET", "/api/dev/mail?to="+url.QueryEscape(email), nil, 200, &out)
	for _, m := range out.Emails {
		if t, ok := strings.CutPrefix(m.Link, "http://roamly.test/"+purpose+"#"); ok {
			return t
		}
	}
	a.Fatalf("no %s email for %s", purpose, email)
	return ""
}

func (a *app) me(c *http.Client) (u store.User) {
	a.Helper()
	a.do(c, "GET", "/api/me", nil, 200, &u)
	return
}

func idle(http.ResponseWriter, *http.Request) {}

func TestSignUpConfirmAndLogIn(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, _ *http.Request) { say(w, `{"type":"refused","message":"no"}`) })
	for _, bad := range []fields{
		{"name": "", "email": "a@x.test", "password": secret},
		{"name": "A", "email": "a@x", "password": secret},
		{"name": "A", "email": "Name <a@x.test>", "password": secret},
		{"name": "A", "email": "a@x.test", "password": "password12"},
	} {
		a.do(browser(), "POST", "/api/auth/signup", bad, 400, nil)
	}
	c := a.signUp(" Asha@X.test ")
	if u := a.me(c); u.Email != "asha@x.test" || u.Name != "Asha" || u.Confirmed || !u.HasPassword || u.HasGoogle {
		t.Fatalf("new account: %+v", u)
	}
	a.do(browser(), "POST", "/api/auth/signup", fields{"name": "B", "email": "asha@x.test", "password": secret}, 409, nil)

	var use struct {
		Limit int `json:"plans_limit"`
	}
	if a.do(c, "GET", "/api/usage", nil, 200, &use); use.Limit != 2 {
		t.Errorf("limit before confirming: %d", use.Limit)
	}
	for range 2 {
		a.stream(c, a.trip(c).Run, 0)
	}
	a.do(c, "POST", "/api/trips", fields{"request": "3 days in Rome"}, 429, nil)

	// Another account must not be able to use the link, and a link works once.
	link := a.token("asha@x.test", "confirm")
	other := a.signUp("other@x.test")
	a.do(other, "POST", "/api/me/confirm", fields{"token": link}, 400, nil)
	a.do(browser(), "POST", "/api/me/confirm", fields{"token": link}, 401, nil)
	a.do(c, "POST", "/api/me/confirm", fields{"token": link}, 204, nil)
	a.do(c, "POST", "/api/me/confirm", fields{"token": link}, 204, nil) // confirmed already
	if !a.me(c).Confirmed {
		t.Error("the email is not confirmed")
	}
	if a.do(c, "GET", "/api/usage", nil, 200, &use); use.Limit != 5 {
		t.Errorf("limit after confirming: %d", use.Limit)
	}

	a.do(c, "POST", "/api/auth/logout", nil, 204, nil)
	a.do(c, "GET", "/api/me", nil, 401, nil)
	a.do(c, "POST", "/api/auth/login", fields{"email": "ASHA@x.test", "password": "wrong password"}, 401, nil)
	a.do(c, "POST", "/api/auth/login", fields{"email": "nobody@x.test", "password": secret}, 401, nil)
	a.do(c, "POST", "/api/auth/login", fields{"email": "ASHA@x.test", "password": secret}, 200, nil)
	if a.me(c).Email != "asha@x.test" {
		t.Error("signed in to another account")
	}
}

func TestLoginGuessing(t *testing.T) {
	a := start(t, idle)
	a.signUp("asha@x.test")
	from := func(ip, password string, want int) {
		t.Helper()
		req, _ := http.NewRequest("POST", a.url+"/api/auth/login", strings.NewReader(`{"email":"asha@x.test","password":"`+password+`"}`))
		req.Header.Set("X-Test-IP", ip)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("from %s: got %d, want %d", ip, res.StatusCode, want)
		}
	}
	for range 8 {
		from("203.0.113.5", "wrong password", 401)
	}
	from("203.0.113.5", secret, 429)
	from("198.51.100.7", secret, 200) // the owner, somewhere else, is not locked out
	// A made-up address in front of the proxy's own does not help.
	from("1.2.3.4, 203.0.113.5", secret, 429)
}

func TestForgottenPassword(t *testing.T) {
	a := start(t, idle)
	old := a.signUp("asha@x.test")
	a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "nobody@x.test"}, 204, nil)
	a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "asha@x.test"}, 204, nil)
	first := a.token("asha@x.test", "reset")
	a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "asha@x.test"}, 204, nil)
	link := a.token("asha@x.test", "reset")
	c := browser()
	set := func(token, password string, want int) {
		t.Helper()
		a.do(c, "POST", "/api/auth/reset", fields{"token": token, "password": password}, want, nil)
	}
	set(first, "quiet maple rocket", 400) // replaced by the second link
	set(a.token("asha@x.test", "confirm"), "quiet maple rocket", 400)
	set(link, "short", 400)
	set(link, "quiet maple rocket", 200)
	set(link, "quiet maple rocket", 400)
	if !a.me(c).Confirmed {
		t.Error("the link did not confirm the email")
	}
	a.do(old, "GET", "/api/me", nil, 401, nil)
	a.do(browser(), "POST", "/api/auth/login", fields{"email": "asha@x.test", "password": secret}, 401, nil)
	a.do(browser(), "POST", "/api/auth/login", fields{"email": "asha@x.test", "password": "quiet maple rocket"}, 200, nil)

	// Emails to one person are limited.
	for range 2 {
		a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "asha@x.test"}, 204, nil)
	}
	a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "asha@x.test"}, 429, nil)
	if _, err := a.store.Pool.Exec(context.Background(), `UPDATE email_links SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	set(a.token("asha@x.test", "reset"), "quiet maple rocket", 400)
}

func TestAccountSettings(t *testing.T) {
	a := start(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			say(w, `{"type":"refused","message":"no"}`)
		}
	})
	c, phone := a.signUp("asha@x.test"), browser()
	a.do(phone, "POST", "/api/auth/login", fields{"email": "asha@x.test", "password": secret}, 200, nil)
	a.do(c, "PATCH", "/api/me", fields{"name": "Asha Rao"}, 200, nil)
	if a.me(phone).Name != "Asha Rao" {
		t.Error("the name was not saved")
	}
	a.do(c, "PUT", "/api/me/password", fields{"current": "wrong", "password": "quiet maple rocket"}, 403, nil)
	a.do(c, "PUT", "/api/me/password", fields{"current": secret, "password": "quiet maple rocket"}, 204, nil)
	a.do(phone, "GET", "/api/me", nil, 401, nil)
	a.me(c)
	a.do(phone, "POST", "/api/auth/login", fields{"email": "asha@x.test", "password": "quiet maple rocket"}, 200, nil)
	a.do(c, "POST", "/api/me/sessions/end", nil, 204, nil)
	a.do(phone, "GET", "/api/me", nil, 401, nil)

	a.stream(c, a.trip(c).Run, 0)
	a.do(c, "POST", "/api/me/delete", fields{"password": "wrong"}, 403, nil)
	a.do(c, "POST", "/api/me/delete", fields{"password": "quiet maple rocket"}, 204, nil)
	a.do(c, "GET", "/api/me", nil, 401, nil)
	var left, forget int
	if err := a.store.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM users) + (SELECT count(*) FROM trips) + (SELECT count(*) FROM sessions),
		(SELECT count(*) FROM river_job WHERE kind = 'forget_run')`).Scan(&left, &forget); err != nil || left != 0 || forget != 1 {
		t.Errorf("left %d rows, %d clean-up jobs, %v", left, forget, err)
	}
	a.signUp("asha@x.test") // the address is free again
}

func TestGoogleAndPasswordShareAnAccount(t *testing.T) {
	a := start(t, idle)
	ctx := context.Background()
	google := func(sub, email string) store.User {
		t.Helper()
		u, err := a.store.GoogleUser(ctx, "google:"+sub, email, "Google Name")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	// Somebody else signed up with this email and never confirmed it: their password and session must stop working.
	thief := a.signUp("victim@x.test")
	before := a.me(thief)
	if u := google("1", "victim@x.test"); u.ID != before.ID || u.HasPassword || !u.Confirmed || !u.HasGoogle {
		t.Errorf("after Google sign-in: %+v", u)
	}
	a.do(thief, "GET", "/api/me", nil, 401, nil)
	a.do(browser(), "POST", "/api/auth/login", fields{"email": "victim@x.test", "password": secret}, 401, nil)

	// A confirmed account keeps its password.
	c := a.signUp("asha@x.test")
	a.do(c, "POST", "/api/me/confirm", fields{"token": a.token("asha@x.test", "confirm")}, 204, nil)
	if u := google("2", "asha@x.test"); u.ID != a.me(c).ID || !u.HasPassword || u.Name != "Asha" {
		t.Errorf("a confirmed account became %+v", u)
	}

	// A Google account finds itself again, takes no second password account, and can set a password.
	u := google("3", "ravi@x.test")
	if again := google("3", "ravi.new@x.test"); again.ID != u.ID || again.Email != "ravi.new@x.test" {
		t.Errorf("second sign-in: %+v", again)
	}
	a.do(browser(), "POST", "/api/auth/signup", fields{"name": "R", "email": "ravi.new@x.test", "password": secret}, 409, nil)
	a.do(browser(), "POST", "/api/auth/forgot", fields{"email": "ravi.new@x.test"}, 204, nil)
	r := browser()
	a.do(r, "POST", "/api/auth/reset", fields{"token": a.token("ravi.new@x.test", "reset"), "password": secret}, 200, nil)
	if got := a.me(r); got.ID != u.ID || !got.HasPassword {
		t.Errorf("after setting a password: %+v", got)
	}
	if moved := google("3", "ravi@x.test"); moved.Email != "ravi.new@x.test" {
		t.Errorf("the sign-in email changed to %s", moved.Email)
	}

	// The version before this one saved Google accounts by subject only, and may still run during an update.
	if _, err := a.store.Pool.Exec(ctx, `INSERT INTO users (subject, email) VALUES ('google:4', 'old@x.test')`); err != nil {
		t.Fatal(err)
	}
	if u := google("4", "old@x.test"); !u.HasGoogle || !u.Confirmed {
		t.Errorf("an account from the earlier version: %+v", u)
	}

	// Without a password, a sensitive step needs a recent sign-in.
	fresh := browser()
	a.do(fresh, "POST", "/api/auth/dev", fields{"email": "dev@x.test"}, 204, nil)
	if _, err := a.store.Pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	a.do(fresh, "PUT", "/api/me/password", fields{"password": secret}, 403, nil)
	a.do(fresh, "POST", "/api/auth/dev", fields{"email": "dev@x.test"}, 204, nil)
	a.do(fresh, "PUT", "/api/me/password", fields{"password": secret}, 204, nil)
	if _, err := a.store.PasswordHash(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing user gave %v", err)
	}
	if auth.CheckPassword("", secret) {
		t.Error("an account without a password accepted one")
	}
}
