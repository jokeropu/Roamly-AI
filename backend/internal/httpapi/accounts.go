package httpapi

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/jokeropu/roamly-ai/backend/internal/auth"
	"github.com/jokeropu/roamly-ai/backend/internal/guard"
	"github.com/jokeropu/roamly-ai/backend/internal/mail"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
)

const (
	confirmTTL = 48 * time.Hour
	resetTTL   = time.Hour
	// freshLogin is how recent a sign-in must be for a sensitive step in an account without a password.
	freshLogin = 15 * time.Minute
	// mailsPerDay stays below the 300 a day of Brevo's free plan.
	mailsPerDay = 280
)

var (
	errLogin     = apiError{http.StatusUnauthorized, "That email and password do not match."}
	errTries     = apiError{http.StatusTooManyRequests, "Too many tries. Wait 15 minutes, or reset your password."}
	errPassword  = apiError{http.StatusForbidden, "That is not your current password."}
	errFresh     = apiError{http.StatusForbidden, "For your safety, log out, continue with Google again, and then repeat this within 15 minutes."}
	errMailLimit = apiError{http.StatusTooManyRequests, "Several emails were sent already. Check your spam folder, or try again in an hour."}
	errMail      = apiError{http.StatusBadGateway, "The email could not be sent. Please try again later."}
	errNoMail    = apiError{http.StatusServiceUnavailable, "Roamly cannot send emails yet. If your address is a Google account, continue with Google."}
)

func (a *API) accountRoutes(r chi.Router) {
	r.Method("POST", "/auth/signup", handler(a.signUp))
	r.Method("POST", "/auth/login", handler(a.logIn))
	r.Method("POST", "/auth/forgot", handler(a.forgot))
	r.Method("POST", "/auth/reset", handler(a.reset))
}

func (a *API) ownAccountRoutes(r chi.Router) {
	r.Method("POST", "/me/confirm", handler(a.confirm))
	r.Method("POST", "/me/confirm/send", handler(a.sendConfirmAgain))
	r.Method("PATCH", "/me", handler(a.rename))
	r.Method("PUT", "/me/password", handler(a.changePassword))
	r.Method("POST", "/me/sessions/end", handler(a.endOtherSessions))
	// Not DELETE, because the password travels in the body.
	r.Method("POST", "/me/delete", handler(a.deleteAccount))
}

// client is the address a request came from. Behind a proxy, only a header that the proxy itself sets can be trusted.
func (a *API) client(r *http.Request) string {
	if a.IPHeader != "" {
		// A proxy that appends puts its own finding last.
		parts := strings.Split(r.Header.Get(a.IPHeader), ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return prefix(ip)
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil {
		return prefix(ip)
	}
	return host
}

// prefix keeps the part of an IPv6 address that belongs to one customer, who can use any address inside it.
func prefix(ip net.IP) string {
	if ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String()
	}
	return ip.String()
}

type limit struct {
	key    string
	max    int
	within time.Duration
}

// within reports whether every limit still has room.
func (a *API) within(r *http.Request, limits ...limit) (bool, error) {
	for _, l := range limits {
		n, err := a.Store.Attempts(r.Context(), auth.Hash(l.key), l.within)
		if err != nil || n >= l.max {
			return false, err
		}
	}
	return true, nil
}

func (a *API) count(r *http.Request, limits ...limit) error {
	keys := make([][]byte, len(limits))
	for i, l := range limits {
		keys[i] = auth.Hash(l.key)
	}
	return a.Store.AddAttempt(r.Context(), keys...)
}

func address(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	parsed, err := netmail.ParseAddress(s)
	_, domain, _ := strings.Cut(s, "@")
	if err != nil || parsed.Address != s || len(s) > 200 || !strings.Contains(domain, ".") {
		return "", bad("Enter a valid email address.")
	}
	return s, nil
}

func (a *API) signUp(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	name, err := text(in.Name, "Your name", 80)
	if err != nil {
		return err
	}
	email, err := address(in.Email)
	if err != nil {
		return err
	}
	if weak := auth.WeakPassword(in.Password, email); weak != "" {
		return bad(weak)
	}
	// A campus or a mobile network can put many people behind one address, so this is generous.
	tries := limit{"signup:" + a.client(r), 50, time.Hour}
	if a.DevLogin {
		tries.max = 5000 // browser tests sign up many people from one computer
	}
	if ok, err := a.within(r, tries); err != nil {
		return err
	} else if !ok {
		return apiError{http.StatusTooManyRequests, "Many accounts were made from this network. Try again in an hour."}
	}
	if err := a.count(r, tries); err != nil {
		return err
	}
	u, err := a.Store.CreateAccount(r.Context(), email, name, auth.HashPassword(in.Password))
	if errors.Is(err, store.ErrTaken) {
		return apiError{http.StatusConflict, "There is already an account with this email. Log in, or continue with Google."}
	}
	if err != nil {
		return err
	}
	if a.Mail != nil {
		// The account works without this email, and the person can ask for another one.
		if err := a.sendConfirm(r, u); err != nil {
			slog.Warn("confirmation email not sent", "error", err)
		}
	}
	if err := a.Auth.SignIn(w, r, u); err != nil {
		return err
	}
	reply(w, http.StatusCreated, u)
	return nil
}

func (a *API) logIn(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	email, err := address(in.Email)
	if err != nil {
		return err
	}
	ip := a.client(r)
	// The strictest limit counts one address from one place, so a stranger cannot lock somebody else out easily.
	limits := []limit{
		{"login:" + ip + " " + email, 8, 15 * time.Minute},
		{"login-from:" + ip, 60, 15 * time.Minute},
		{"login-to:" + email, 100, time.Hour},
	}
	if ok, err := a.within(r, limits...); err != nil {
		return err
	} else if !ok {
		return errTries
	}
	u, hash, err := a.Store.PasswordUser(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if !auth.CheckPassword(hash, in.Password) {
		if err := a.count(r, limits...); err != nil {
			return err
		}
		return errLogin
	}
	if err := a.Auth.SignIn(w, r, u); err != nil {
		return err
	}
	reply(w, 200, u)
	return nil
}

// send emails a new link of the given purpose, within the limits for one address and for the whole day.
func (a *API) send(r *http.Request, u store.User, purpose string, ttl time.Duration, m mail.Message) error {
	limits := []limit{{"mail:" + purpose + u.ID, 4, time.Hour}}
	if !a.DevLogin { // a local copy sends nothing
		limits = append(limits, limit{"mail-all", mailsPerDay, 24 * time.Hour})
	}
	if ok, err := a.within(r, limits...); err != nil {
		return err
	} else if !ok {
		return errMailLimit
	}
	if err := a.count(r, limits...); err != nil {
		return err
	}
	t := auth.Token()
	if err := a.Store.CreateLink(r.Context(), auth.Hash(t), u.ID, purpose, ttl); err != nil {
		return err
	}
	m.To = u.Email
	// The part after # is never sent to a server, so the link stays out of logs.
	m.Link = a.PublicURL + "/" + purpose + "#" + t
	if err := a.Mail.Send(r.Context(), m); err != nil {
		slog.Error("email failed", "purpose", purpose, "error", err)
		return errMail
	}
	return nil
}

func (a *API) sendConfirm(r *http.Request, u store.User) error {
	return a.send(r, u, "confirm", confirmTTL, mail.Message{
		Subject: "Confirm your email for Roamly",
		Text:    "Confirm that this is your email address, so that you can plan more trips and reset your password if you forget it.",
		Button:  "Confirm my email",
		After:   "The link works for 48 hours. If you did not sign up for Roamly, ignore this email.",
	})
}

func (a *API) forgot(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	email, err := address(in.Email)
	if err != nil {
		return err
	}
	if a.Mail == nil {
		return errNoMail
	}
	tries := limit{"forgot:" + a.client(r), 20, time.Hour}
	if ok, err := a.within(r, tries); err != nil {
		return err
	} else if !ok {
		return errMailLimit
	}
	if err := a.count(r, tries); err != nil {
		return err
	}
	u, err := a.Store.AccountByEmail(r.Context(), email)
	if err == nil {
		err = a.send(r, u, "reset", resetTTL, mail.Message{
			Subject: "Choose a new Roamly password",
			Text:    "Somebody asked for a new password for your Roamly account. Choose one here.",
			Button:  "Choose a new password",
			After:   "The link works for one hour. If this was not you, ignore this email and your password stays the same.",
		})
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) reset(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	if weak := auth.WeakPassword(in.Password, ""); weak != "" {
		return bad(weak)
	}
	u, err := a.Store.ResetPassword(r.Context(), auth.Hash(in.Token), auth.HashPassword(in.Password))
	if errors.Is(err, store.ErrNotFound) {
		return bad("This link has expired or was used already. Ask for a new one.")
	}
	if err != nil {
		return err
	}
	if err := a.Auth.SignIn(w, r, u); err != nil {
		return err
	}
	reply(w, 200, u)
	return nil
}

func (a *API) confirm(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	u := auth.UserFrom(r.Context())
	err := a.Store.ConfirmEmail(r.Context(), auth.Hash(in.Token), u.ID)
	// A second click on a used link is fine when the email is confirmed.
	if errors.Is(err, store.ErrNotFound) && !u.Confirmed {
		return bad("This link has expired, or it belongs to another account. You can send a new one from Settings.")
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) sendConfirmAgain(w http.ResponseWriter, r *http.Request) error {
	u := auth.UserFrom(r.Context())
	if a.Mail == nil {
		return errNoMail
	}
	if !u.Confirmed {
		if err := a.sendConfirm(r, u); err != nil {
			return err
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) rename(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	name, err := text(in.Name, "Your name", 80)
	if err != nil {
		return err
	}
	u := auth.UserFrom(r.Context())
	if err := a.Store.SetName(r.Context(), u.ID, name); err != nil {
		return err
	}
	u.Name = name
	reply(w, 200, u)
	return nil
}

// prove asks for the current password again, or for a recent sign-in when the account has no password.
// It keeps an open browser from being enough to take over an account.
func (a *API) prove(r *http.Request, password string) error {
	u := auth.UserFrom(r.Context())
	if !u.HasPassword {
		age, err := a.Store.SessionAge(r.Context(), a.Auth.Session(r))
		if err == nil && age > freshLogin {
			return errFresh
		}
		return err
	}
	tries := limit{"prove:" + u.ID, 8, 15 * time.Minute}
	if ok, err := a.within(r, tries); err != nil {
		return err
	} else if !ok {
		return errTries
	}
	hash, err := a.Store.PasswordHash(r.Context(), u.ID)
	if err != nil {
		return err
	}
	if !auth.CheckPassword(hash, password) {
		if err := a.count(r, tries); err != nil {
			return err
		}
		return errPassword
	}
	return nil
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	u := auth.UserFrom(r.Context())
	if weak := auth.WeakPassword(in.Password, u.Email); weak != "" {
		return bad(weak)
	}
	if err := a.prove(r, in.Current); err != nil {
		return err
	}
	err := a.Store.SetPassword(r.Context(), u.ID, auth.HashPassword(in.Password), a.Auth.Session(r))
	if errors.Is(err, store.ErrTaken) {
		return apiError{http.StatusConflict, "Another account already uses this email with a password."}
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) endOtherSessions(w http.ResponseWriter, r *http.Request) error {
	if err := a.Store.EndOtherSessions(r.Context(), auth.UserFrom(r.Context()).ID, a.Auth.Session(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) deleteAccount(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Password string `json:"password"`
	}
	if err := read(w, r, &in); err != nil {
		return err
	}
	if err := a.prove(r, in.Password); err != nil {
		return err
	}
	if err := a.Store.DeleteAccount(r.Context(), auth.UserFrom(r.Context()).ID, a.Queue.Forget); err != nil {
		if errors.Is(err, store.ErrPlanning) {
			return apiError{http.StatusConflict, "A trip is still being planned. Stop it or wait until it is done, then delete your account."}
		}
		return err
	}
	return a.endSession(w, r)
}

func (a *API) endSession(w http.ResponseWriter, r *http.Request) error {
	if err := a.Auth.SignOut(w, r); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// limits gives a smaller daily allowance to an account whose email is not confirmed, because anyone can make those.
func (a *API) limits(u store.User) store.Limits {
	l := a.Limits
	if !u.Confirmed && a.UnconfirmedRuns < l.Runs {
		l.Runs = a.UnconfirmedRuns
	}
	return l
}

// devMail shows the emails that a local copy would have sent.
func (a *API) devMail(box *mail.Box) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"emails": box.To(guard.Clean(strings.ToLower(r.URL.Query().Get("to"))))})
	}
}
