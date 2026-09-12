package admin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	qorlogin "github.com/qor5/x/v3/login"
	"gorm.io/gorm"
)

var (
	errStaffAccessDenied = errors.New("staff access is required")
	errSuperAdminOnly    = errors.New("this action requires a super administrator")
)

func currentStaff(request *http.Request) (*StaffUser, error) {
	staff, ok := request.Context().Value(qorlogin.UserKey).(*StaffUser)
	if !ok || staff == nil || !staff.IsActive || !staff.Role.Valid() {
		return nil, errStaffAccessDenied
	}
	return staff, nil
}

func currentSuperAdmin(request *http.Request) (*StaffUser, error) {
	staff, err := currentStaff(request)
	if err != nil {
		return nil, err
	}
	if staff.Role != StaffRoleSuperAdmin {
		return nil, errSuperAdminOnly
	}
	return staff, nil
}

func staffGuard(logoutURL string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		staff, found := request.Context().Value(qorlogin.UserKey).(*StaffUser)
		if !found || staff == nil {
			next.ServeHTTP(responseWriter, request)
			return
		}
		if !staff.IsActive || !staff.Role.Valid() {
			if request.URL.Path == logoutURL {
				next.ServeHTTP(responseWriter, request)
				return
			}
			http.Redirect(responseWriter, request, logoutURL, http.StatusSeeOther)
			return
		}
		next.ServeHTTP(responseWriter, request)
	})
}

func adminSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		responseWriter.Header().Set("Cache-Control", "no-store")
		responseWriter.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		responseWriter.Header().Set("Referrer-Policy", "no-referrer")
		responseWriter.Header().Set("X-Content-Type-Options", "nosniff")
		responseWriter.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(responseWriter, request)
	})
}

func recoverAdminPanic(next http.Handler, logger interface{ Error(string, ...any) }) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("admin panic recovered", "panic", recovered, "path", request.URL.Path)
				http.Error(responseWriter, "An unexpected error occurred.", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(responseWriter, request)
	})
}

func recordAdminAudit(database *gorm.DB, staff *StaffUser, eventType, subjectType, subjectID string, request *http.Request) error {
	metadata, err := json.Marshal(struct {
		AdminUserID uint   `json:"admin_user_id"`
		AdminEmail  string `json:"admin_email"`
	}{
		AdminUserID: staff.ID,
		AdminEmail:  staff.Account,
	})
	if err != nil {
		return fmt.Errorf("encode admin audit metadata: %w", err)
	}
	if err := database.Exec(`
		INSERT INTO audit_events (actor_id, event_type, subject_type, subject_id, request_id, source_ip, metadata)
		VALUES (NULL, ?, ?, NULLIF(?, '')::uuid, ?, ?, ?::jsonb)
	`, eventType, subjectType, subjectID, adminRequestID(request), sourceIP(request), string(metadata)).Error; err != nil {
		return fmt.Errorf("record admin audit event: %w", err)
	}
	return nil
}

func adminRequestID(request *http.Request) string {
	if candidate := strings.TrimSpace(request.Header.Get("X-Request-ID")); len(candidate) >= 8 && len(candidate) <= 128 {
		return candidate
	}
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err == nil {
		return "admin-" + hex.EncodeToString(bytes)
	}
	return "admin-" + time.Now().UTC().Format("20060102150405.000000000")
}

func sourceIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if remoteAddress := strings.TrimSpace(request.RemoteAddr); remoteAddress != "" {
		return remoteAddress
	}
	return "unknown"
}
