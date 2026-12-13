package session

import (
	"context"
	"net/http"
)

// SessionMiddleware attaches request-scoped session access before CSRF/auth.
func (sm *SessionManager) SessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, id := sm.store.GetSession(r)
		if data == nil {
			data, id = sm.store.StartSession(w, r)
		}
		sess := &Session{id: id, data: data, manager: sm, w: w}
		ctx := context.WithValue(r.Context(), sessionKey, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
