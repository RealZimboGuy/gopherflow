package core

type ctxKey string

const (
	CtxKeyExecutorId ctxKey = ctxKey("executorId")
	CtxKeyUsername   ctxKey = ctxKey("username")
	CtxKeyUserRole   ctxKey = ctxKey("userRole")
	CtxKeyWorkerId   ctxKey = ctxKey("worker_id")
)
