package controllers

import "net/http"

// RegisterRoutes wires the HTTP routes for this controller.
func (c *WorkflowsController) RegisterRoutes() { c.Routes(http.DefaultServeMux) }

// Routes registers this controller's routes on mux.
func (c *WorkflowsController) Routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/workflows", c.RequireAdmin(c.handleCreateWorkflow))
	mux.HandleFunc("/api/workflows/{id}", c.RequireAuth(c.handleGetWorkflowById))
	mux.HandleFunc("/api/workflowByExternalId/{externalId}", c.RequireAuth(c.handleGetWorkflowByExternalId))
	mux.HandleFunc("/api/createAndWait", c.RequireAdmin(c.handleCreateAndWaitWorkflow))
	mux.HandleFunc("/api/workflows/search", c.RequireAuth(c.handleSearchWorkflows))
	mux.HandleFunc("/api/definitions", c.RequireAuth(c.handleListWorkflowDefinitions))
	mux.HandleFunc("/api/definitions/{name}", c.RequireAuth(c.handleGetWorkflowDefinitionByName))
	mux.HandleFunc("POST /api/workflows/{id}/restore", c.RequireAdmin(c.handleRestoreWorkflow))
	mux.HandleFunc("POST /api/workflows/{id}/state", c.RequireAdmin(c.handleUpdateWorkflowState))
	mux.HandleFunc("POST /api/workflows/{id}/stateAndWait", c.RequireAdmin(c.handleUpdateWorkflowStateAndWait))
	mux.HandleFunc("POST /api/workflows/{id}/statevars", c.RequireAdmin(c.handleUpdateStateVar))
	mux.HandleFunc("POST /api/workflows/{id}/signal", c.RequireAdmin(c.handleSignalWorkflow))
}
func (c *ActionsController) RegisterRoutes() { c.Routes(http.DefaultServeMux) }

// Routes registers this controller's routes on mux.
func (c *ActionsController) Routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/actions/byWorkflowId/{id}", c.RequireAuth(c.handleGetActionsForWorkflow))
}
func (c *ExecutorsController) RegisterRoutes() { c.Routes(http.DefaultServeMux) }

// Routes registers this controller's routes on mux.
func (c *ExecutorsController) Routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/executors", c.RequireAuth(c.handleGetExecutors))
}
