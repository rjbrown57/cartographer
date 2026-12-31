package accesscmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

// TestAccessRequestCleansUpSession verifies each command revokes its temporary
// session even when the requested operation fails after login.
func TestAccessRequestCleansUpSession(t *testing.T) {
	for _, tc := range []struct {
		name         string
		loginStatus  int
		actionStatus int
		logoutStatus int
		payload      any
		expected     []string
		wantError    bool
	}{
		{"success", http.StatusOK, http.StatusOK, http.StatusOK, nil, []string{"login", "action", "logout"}, false},
		{"operation failure", http.StatusOK, http.StatusForbidden, http.StatusOK, nil, []string{"login", "action", "logout"}, true},
		{"invalid payload", http.StatusOK, http.StatusOK, http.StatusOK, make(chan bool), []string{"login", "logout"}, true},
		{"rejected login", http.StatusUnauthorized, http.StatusOK, http.StatusOK, nil, []string{"login"}, true},
		{"cleanup failure", http.StatusOK, http.StatusOK, http.StatusTooManyRequests, nil, []string{"login", "action", "logout"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := []string{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.URL.Path == "/v1/access/session" && r.Method == http.MethodPost:
					calls = append(calls, "login")
					if tc.loginStatus == http.StatusOK {
						http.SetCookie(w, &http.Cookie{Name: "cartographer_session", Value: "temporary-token", Path: "/", HttpOnly: true})
					}
					w.WriteHeader(tc.loginStatus)
					_, _ = io.WriteString(w, `{}`)
					return
				case r.URL.Path == "/v1/access/session" && r.Method == http.MethodDelete:
					calls = append(calls, "logout")
					w.WriteHeader(tc.logoutStatus)
				case r.URL.Path == "/v1/access/services":
					calls = append(calls, "action")
					w.WriteHeader(tc.actionStatus)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				cookie, err := r.Cookie("cartographer_session")
				if err != nil || cookie.Value != "temporary-token" {
					t.Errorf("missing temporary session cookie: %v", err)
				}
				if r.Header.Get("X-Cartographer-Request") != "1" {
					t.Error("missing request verification header")
				}
				_, _ = io.WriteString(w, `{"secret":"show-once"}`)
			}))
			defer server.Close()
			previousURL, previousUser, previousPassword := webURL, username, password
			webURL, username, password = server.URL, "root", "test-password"
			defer func() {
				webURL, username, password = previousURL, previousUser, previousPassword
			}()
			body, err := accessRequest(http.MethodPost, "/v1/access/services", tc.payload)
			if tc.wantError != (err != nil) {
				t.Fatalf("error = %v, want error = %v", err, tc.wantError)
			}
			if !tc.wantError && string(body) != `{"secret":"show-once"}` {
				t.Fatalf("successful response lost after cleanup: %s", body)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(calls, tc.expected) {
				t.Fatalf("calls = %v, want %v", calls, tc.expected)
			}
		})
	}
}
