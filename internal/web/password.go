package web

import (
	"bytes"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/controllers"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength is the shortest password the console accepts when a password is changed.
const MinPasswordLength = 8

// errPasswordTooShort is shown when a new password is shorter than MinPasswordLength.
const errPasswordTooShort = "The new password must be at least 8 characters"

// sessionUser returns the user signed in through the console session cookie, or nil. A request authenticated
// only by an API key has no session user: changing a password is a console action.
func (wc *WebController) sessionUser(r *http.Request) *domain.User {
	c, err := r.Cookie("sessionId")
	if err != nil || c.Value == "" {
		return nil
	}
	u, err := wc.userRepo.FindBySessionID(c.Value, time.Now().UTC())
	if err != nil {
		return nil
	}
	return u
}

func (wc *WebController) passwordPageHandler(w http.ResponseWriter, r *http.Request) {
	u := wc.sessionUser(r)
	if u == nil {
		http.Error(w, "Forbidden: sign in to the console to change your password", http.StatusForbidden)
		return
	}
	wc.renderPasswordPage(w, r, u, "", r.URL.Query().Get("ok") == "1")
}

func (wc *WebController) passwordSubmitHandler(w http.ResponseWriter, r *http.Request) {
	u := wc.sessionUser(r)
	if u == nil {
		http.Error(w, "Forbidden: sign in to the console to change your password", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	current, newPw, confirm := r.FormValue("current"), r.FormValue("new"), r.FormValue("confirm")

	if bcrypt.CompareHashAndPassword([]byte(u.Password), []byte(current)) != nil {
		wc.renderPasswordPage(w, r, u, "Current password is incorrect", false)
		return
	}
	if len(newPw) < MinPasswordLength {
		wc.renderPasswordPage(w, r, u, errPasswordTooShort, false)
		return
	}
	if newPw != confirm {
		wc.renderPasswordPage(w, r, u, "New passwords do not match", false)
		return
	}
	if err := wc.setPassword(u.ID, newPw); err != nil {
		slog.Error("Failed to change password", "user_id", u.ID, "error", err)
		http.Error(w, "Server error", http.StatusInternalServerError)
		return
	}
	slog.Info("User changed their password", "username", u.Username)
	http.Redirect(w, r, "/account/password?ok=1", http.StatusSeeOther)
}

// setPassword hashes password and stores it for the user.
func (wc *WebController) setPassword(userID int64, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return wc.userRepo.UpdatePassword(userID, string(hash))
}

func (wc *WebController) renderPasswordPage(w http.ResponseWriter, r *http.Request, u *domain.User, errMsg string, success bool) {
	data := struct {
		Title       string
		CurrentPath string
		IsAdmin     bool
		Username    string
		Error       string
		Success     bool
	}{
		Title:       "Change password",
		CurrentPath: "/account/password",
		IsAdmin:     controllers.IsAdmin(r),
		Username:    u.Username,
		Error:       errMsg,
		Success:     success,
	}
	tmpl, err := template.New("").Funcs(template.FuncMap{"hasPrefix": hasPrefix}).ParseFS(
		templatesFS,
		"templates/fragments/header.html",
		"templates/fragments/nav.html",
		"templates/account/password.html",
	)
	if err != nil {
		slog.Error("Failed to parse password template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "account_password", data); err != nil {
		slog.Error("Failed to execute password template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}
