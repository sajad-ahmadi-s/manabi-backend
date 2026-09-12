package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	qorlogin "github.com/qor5/x/v3/login"
)

func TestStaffGuardAllowsDisabledStaffToLogOut(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		called = true
		responseWriter.WriteHeader(http.StatusNoContent)
	})
	guard := staffGuard("/auth/logout", next)

	request := httptest.NewRequest(http.MethodGet, "/auth/logout", nil)
	request = request.WithContext(context.WithValue(request.Context(), qorlogin.UserKey, &StaffUser{
		Role:     StaffRoleSuperAdmin,
		IsActive: false,
	}))
	response := httptest.NewRecorder()
	guard.ServeHTTP(response, request)

	if !called || response.Code != http.StatusNoContent {
		t.Fatalf("logout response = %d, handler called = %v; want 204 and true", response.Code, called)
	}
}

func TestStaffGuardRejectsDisabledStaffOutsideLogout(t *testing.T) {
	guard := staffGuard("/auth/logout", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("disabled staff request reached protected handler")
	}))
	request := httptest.NewRequest(http.MethodGet, "/accounts", nil)
	request = request.WithContext(context.WithValue(request.Context(), qorlogin.UserKey, &StaffUser{
		Role:     StaffRoleSuperAdmin,
		IsActive: false,
	}))
	response := httptest.NewRecorder()
	guard.ServeHTTP(response, request)

	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/auth/logout" {
		t.Fatalf("disabled staff response = %d location %q, want 303 /auth/logout", response.Code, response.Header().Get("Location"))
	}
}
