package web

import (
	"html"
	"io/fs"
	"net/http"

	"github.com/RealZimboGuy/gopherflow/internal/controllers"
)

func (c *WebController) RegisterRoutes() { c.Routes(http.DefaultServeMux) }

// Routes registers this controller's routes on mux.
func (c *WebController) Routes(mux *http.ServeMux) {

	// Static files (images)
	imagesSub, err := fs.Sub(templatesFS, "images")
	if err != nil {
		panic(err)
	}
	mux.Handle("/images/", http.StripPrefix("/images/", http.FileServer(http.FS(imagesSub))))

	// Public routes
	mux.HandleFunc("GET /login", c.loginPageHandler)
	mux.HandleFunc("POST /login", c.loginSubmitHandler)

	// Protected routes
	mux.HandleFunc("/", c.RequireAuth(c.handler))
	mux.HandleFunc("POST /logout", c.RequireAuth(c.logoutHandler))
	// Home dashboard fragments
	mux.HandleFunc("GET /home/overview", c.RequireAuth(c.overviewHandler))
	mux.HandleFunc("GET /home/inprogresscount", c.RequireAuth(c.inProgressTopHandler))
	mux.HandleFunc("GET /home/nextexecutioncount", c.RequireAuth(c.nextExecutionTopHandler))
	// Settings page
	mux.HandleFunc("GET /settings", c.RequireAdmin(c.settingsHandler))
	// Search page and results
	mux.HandleFunc("GET /search", c.RequireAuth(c.searchPageHandler))
	mux.HandleFunc("GET /search/results", c.RequireAuth(c.searchResultsHandler))
	mux.HandleFunc("GET /search/states", c.RequireAuth(c.searchStatesHandler))
	mux.HandleFunc("GET /details/{id}", c.RequireAuth(c.workflowDetailsHandler))
	mux.HandleFunc("POST /details/{id}/restore", c.RequireAdmin(c.restoreHandler))
	// Executors page
	mux.HandleFunc("GET /executors", c.RequireAuth(c.executorsHandler))
	mux.HandleFunc("GET /executors/live", c.RequireAuth(c.executorsLiveHandler))
	// Full page list of definitions
	mux.HandleFunc("GET /definitions", c.RequireAuth(c.definitionsHandler))
	// Detail fragment; support both /definitions/{name} and /definitions/{group}/{name}
	mux.HandleFunc("GET /definitions/{name}", c.RequireAuth(c.definitionByNameHandler))
	mux.HandleFunc("GET /definitions/{group}/{name}", c.RequireAuth(c.definitionByNameHandler))
	// Create workflow page for a given definition
	mux.HandleFunc("GET /definitions/{name}/create", c.RequireAdmin(c.createWorkflowPageHandler))
	// User management pages
	mux.HandleFunc("GET /account/password", c.RequireAuth(c.passwordPageHandler))
	mux.HandleFunc("POST /account/password", c.RequireAuth(c.passwordSubmitHandler))

	mux.HandleFunc("GET /users", c.RequireAdmin(c.usersHandler))
	mux.HandleFunc("GET /users/create", c.RequireAdmin(c.createUserHandler))
	mux.HandleFunc("POST /users/create", c.RequireAdmin(c.createUserSubmitHandler))
	mux.HandleFunc("GET /users/{id}/edit", c.RequireAdmin(c.editUserHandler))
	mux.HandleFunc("POST /users/{id}/edit", c.RequireAdmin(c.editUserSubmitHandler))
	mux.HandleFunc("POST /users/{id}/delete", c.RequireAdmin(c.deleteUserHandler))
}

// RequireAdmin is RequireAuth plus a 403 page for any user whose role is not ADMIN. It never redirects to login.
func (wc *WebController) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return wc.RequireAdminOr(next, func(w http.ResponseWriter, r *http.Request) {
		writeForbiddenPage(w, controllers.ForbiddenMessage+". Ask an administrator for access.")
	})
}

// writeForbiddenPage renders the minimal 403 page with the given message.
func writeForbiddenPage(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte("<!DOCTYPE html><html><body style=\"font-family:sans-serif;padding:2rem\"><h1>403 Forbidden</h1><p>" +
		html.EscapeString(message) + "</p><p><a href=\"/\">Back to the dashboard</a></p></body></html>"))
}
