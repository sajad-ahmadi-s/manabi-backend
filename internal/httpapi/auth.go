package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sajad-ahmadi-s/manabi-backend/internal/auth"
)

const refreshCookieName = "azmoon_saz_refresh"

type principalContextKey struct{}

type authenticationHandlers struct {
	authenticator         *auth.Authenticator
	secureCookies         bool
	refreshCookieSameSite string
	attemptRateLimit      *RateLimit
	passwordResetTokenTTL time.Duration
}

type registerRequest struct {
	Email       string    `json:"email"`
	Password    string    `json:"password"`
	DisplayName string    `json:"display_name"`
	Role        auth.Role `json:"role"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type updateProfileRequest struct {
	DisplayName string `json:"display_name"`
}

type passwordResetRequest struct {
	Email string `json:"email"`
}
type passwordResetConfirmRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

type sessionResponse struct {
	Account      auth.Account `json:"account"`
	AccessToken  string       `json:"access_token"`
	ExpiresAt    time.Time    `json:"expires_at"`
	RefreshToken string       `json:"refresh_token,omitempty"`
}

func (handlers authenticationHandlers) register(responseWriter http.ResponseWriter, request *http.Request) {
	var body registerRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	if !handlers.allowAttempt("register", request, body.Email) {
		writeError(responseWriter, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please retry later.")
		return
	}
	session, err := handlers.authenticator.Register(request.Context(), auth.RegisterInput{
		Email:       body.Email,
		Password:    body.Password,
		DisplayName: body.DisplayName,
		Role:        body.Role,
	}, requestMetadata(request))
	if err != nil {
		writeAuthenticationError(responseWriter, err, false)
		return
	}
	handlers.writeSession(responseWriter, request, session, http.StatusCreated)
}

func (handlers authenticationHandlers) login(responseWriter http.ResponseWriter, request *http.Request) {
	var body loginRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	if !handlers.allowAttempt("login", request, body.Email) {
		writeError(responseWriter, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please retry later.")
		return
	}
	session, err := handlers.authenticator.Login(request.Context(), auth.LoginInput{
		Email:    body.Email,
		Password: body.Password,
	}, requestMetadata(request))
	if err != nil {
		writeAuthenticationError(responseWriter, err, true)
		return
	}
	handlers.writeSession(responseWriter, request, session, http.StatusOK)
}

func (handlers authenticationHandlers) requestPasswordReset(responseWriter http.ResponseWriter, request *http.Request) {
	var body passwordResetRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	if !handlers.allowAttempt("password-reset", request, body.Email) {
		writeError(responseWriter, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please retry later.")
		return
	}
	err := handlers.authenticator.RequestPasswordReset(request.Context(), body.Email, requestMetadata(request), time.Now().Add(1*time.Hour))
	if errors.Is(err, auth.ErrInvalidInput) {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The email address is invalid.")
		return
	}
	if err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		return
	}
	responseWriter.WriteHeader(http.StatusAccepted)
}

func (handlers authenticationHandlers) confirmPasswordReset(responseWriter http.ResponseWriter, request *http.Request) {
	var body passwordResetConfirmRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	err := handlers.authenticator.ConfirmPasswordReset(request.Context(), body.Token, body.NewPassword, requestMetadata(request))
	switch {
	case errors.Is(err, auth.ErrInvalidInput):
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The reset token or new password is invalid.")
	case errors.Is(err, auth.ErrInvalidSession):
		writeError(responseWriter, http.StatusUnauthorized, "invalid_token", "The reset token is invalid or expired.")
	case err != nil:
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	default:
		responseWriter.WriteHeader(http.StatusNoContent)
	}
}

func (handlers authenticationHandlers) refresh(responseWriter http.ResponseWriter, request *http.Request) {
	refreshToken, native, err := refreshTokenFromRequest(request)
	if err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	session, err := handlers.authenticator.Refresh(request.Context(), refreshToken, requestMetadata(request))
	if err != nil {
		writeAuthenticationError(responseWriter, err, true)
		return
	}
	handlers.writeSessionForClient(responseWriter, session, http.StatusOK, native)
}

func (handlers authenticationHandlers) logout(responseWriter http.ResponseWriter, request *http.Request) {
	refreshToken, native, err := refreshTokenFromRequest(request)
	if err == nil {
		if err := handlers.authenticator.Logout(request.Context(), refreshToken, requestMetadata(request)); err != nil {
			writeAuthenticationError(responseWriter, err, true)
			return
		}
	}
	if !native {
		handlers.clearRefreshCookie(responseWriter)
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func (handlers authenticationHandlers) me(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return
	}
	writeJSON(responseWriter, http.StatusOK, account)
}

func (handlers authenticationHandlers) changePassword(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return
	}
	var body changePasswordRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	if err := handlers.authenticator.ChangePassword(request.Context(), account.ID, body.CurrentPassword, body.NewPassword, requestMetadata(request)); err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			writeError(responseWriter, http.StatusUnauthorized, "invalid_credentials", "The current password is incorrect.")
		case errors.Is(err, auth.ErrInvalidInput):
			writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The new password does not meet the password policy.")
		default:
			writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		}
		return
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func (handlers authenticationHandlers) updateProfile(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return
	}
	var body updateProfileRequest
	if err := decodeJSON(request, &body); err != nil {
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The request body is invalid.")
		return
	}
	updated, err := handlers.authenticator.UpdateProfile(request.Context(), account.ID, body.DisplayName, requestMetadata(request))
	if err != nil {
		if errors.Is(err, auth.ErrInvalidInput) {
			writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The display name is invalid.")
			return
		}
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		return
	}
	writeJSON(responseWriter, http.StatusOK, updated)
}

func (handlers authenticationHandlers) revokeAllSessions(responseWriter http.ResponseWriter, request *http.Request) {
	account, ok := currentAccount(request.Context())
	if !ok {
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
		return
	}
	if err := handlers.authenticator.RevokeAllSessions(request.Context(), account.ID, requestMetadata(request)); err != nil {
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
		return
	}
	responseWriter.WriteHeader(http.StatusNoContent)
}

func (handlers authenticationHandlers) allowAttempt(action string, request *http.Request, email string) bool {
	key := action + ":" + clientIP(request) + ":" + strings.ToLower(strings.TrimSpace(email))
	return handlers.attemptRateLimit.allow(key, time.Now())
}

func (handlers authenticationHandlers) writeSession(responseWriter http.ResponseWriter, request *http.Request, session auth.Session, status int) {
	handlers.writeSessionForClient(responseWriter, session, status, isNativeClient(request))
}

func (handlers authenticationHandlers) writeSessionForClient(responseWriter http.ResponseWriter, session auth.Session, status int, native bool) {
	response := sessionResponse{
		Account:     session.Account,
		AccessToken: session.AccessToken,
		ExpiresAt:   session.ExpiresAt,
	}
	if native {
		response.RefreshToken = session.RefreshToken
	} else {
		handlers.setRefreshCookie(responseWriter, session.RefreshToken, session.RefreshExpiresAt)
	}
	writeJSON(responseWriter, status, response)
}

func (handlers authenticationHandlers) setRefreshCookie(responseWriter http.ResponseWriter, refreshToken string, expiresAt time.Time) {
	http.SetCookie(responseWriter, &http.Cookie{
		Name:     refreshCookieName,
		Value:    refreshToken,
		Path:     "/v1/auth",
		Expires:  expiresAt,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   handlers.secureCookies,
		SameSite: cookieSameSite(handlers.refreshCookieSameSite),
	})
}

func (handlers authenticationHandlers) clearRefreshCookie(responseWriter http.ResponseWriter) {
	http.SetCookie(responseWriter, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/v1/auth",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   handlers.secureCookies,
		SameSite: cookieSameSite(handlers.refreshCookieSameSite),
	})
}

func cookieSameSite(value string) http.SameSite {
	switch value {
	case "strict":
		return http.SameSiteStrictMode
	case "none":
		return http.SameSiteNoneMode
	default:
		return http.SameSiteLaxMode
	}
}

func refreshTokenFromRequest(request *http.Request) (string, bool, error) {
	if isNativeClient(request) {
		var body refreshRequest
		if err := decodeJSON(request, &body); err != nil {
			return "", true, err
		}
		return body.RefreshToken, true, nil
	}
	cookie, err := request.Cookie(refreshCookieName)
	if err != nil {
		return "", false, err
	}
	return cookie.Value, false, nil
}

func isNativeClient(request *http.Request) bool {
	return request.Header.Get("X-Client-Type") == "native"
}

func requestMetadata(request *http.Request) auth.RequestMeta {
	return auth.RequestMeta{
		RequestID: RequestID(request.Context()),
		SourceIP:  clientIP(request),
		UserAgent: request.UserAgent(),
	}
}

func authenticate(authenticator *auth.Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		accessToken, ok := bearerToken(request.Header.Get("Authorization"))
		if !ok {
			writeError(responseWriter, http.StatusUnauthorized, "invalid_session", "Authentication is required.")
			return
		}
		account, err := authenticator.Authenticate(request.Context(), accessToken)
		if err != nil {
			writeAuthenticationError(responseWriter, err, true)
			return
		}
		contextWithAccount := context.WithValue(request.Context(), principalContextKey{}, account)
		next.ServeHTTP(responseWriter, request.WithContext(contextWithAccount))
	})
}

func bearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || scheme != "Bearer" || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

func currentAccount(ctx context.Context) (auth.Account, bool) {
	account, ok := ctx.Value(principalContextKey{}).(auth.Account)
	return account, ok
}

func writeAuthenticationError(responseWriter http.ResponseWriter, err error, hideCredentials bool) {
	switch {
	case errors.Is(err, auth.ErrEmailAlreadyUsed):
		writeError(responseWriter, http.StatusConflict, "email_already_used", "An account already uses this email address.")
	case errors.Is(err, auth.ErrInvalidInput):
		writeError(responseWriter, http.StatusBadRequest, "invalid_request", "The provided account details are invalid.")
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrInvalidSession), errors.Is(err, auth.ErrRefreshTokenReuse), errors.Is(err, auth.ErrAccountInactive):
		message := "Authentication failed."
		if !hideCredentials {
			message = "The provided account details are invalid."
		}
		writeError(responseWriter, http.StatusUnauthorized, "invalid_session", message)
	default:
		writeError(responseWriter, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")
	}
}
