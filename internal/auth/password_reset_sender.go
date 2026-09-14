package auth

import (
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
)

// SMTPPasswordResetSender sends a plain-text reset message through an SMTP relay.
type SMTPPasswordResetSender struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	BaseURL  string
}

func (sender SMTPPasswordResetSender) SendPasswordReset(_ context.Context, account Account, token string) error {
	link := sender.BaseURL + "/reset-password?token=" + token
	body := fmt.Sprintf("To: %s\r\nSubject: Azmoon Saz password reset\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nReset your password using this link:\n%s\n", account.Email, link)
	return smtp.SendMail(sender.Host+":"+sender.Port, smtp.PlainAuth("", sender.Username, sender.Password, sender.Host), sender.From, []string{account.Email}, []byte(body))
}

// LoggingPasswordResetSender is intended only for local development.
type LoggingPasswordResetSender struct{ Logger *slog.Logger }

func (sender LoggingPasswordResetSender) SendPasswordReset(_ context.Context, account Account, token string) error {
	logger := sender.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("password reset token generated for development", "email", account.Email, "token", token)
	return nil
}
