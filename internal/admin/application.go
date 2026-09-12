package admin

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	adminlogin "github.com/qor5/admin/v3/login"
	"github.com/qor5/admin/v3/presets"
	"github.com/qor5/admin/v3/presets/gorm2op"
	"github.com/qor5/web/v3"
	qorlogin "github.com/qor5/x/v3/login"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/sajad-ahmadi-s/azmoon-saz-backend/internal/config"
)

// Application owns the internal admin server and its database connection.
type Application struct {
	Server   *http.Server
	database *sql.DB
}

// New connects the separate admin data access layer, ensures an initial staff
// user when needed, and constructs the QOR5 handler.
func New(ctx context.Context, configuration config.AdminConfig, logger *slog.Logger) (*Application, error) {
	if logger == nil {
		logger = slog.Default()
	}

	database, err := gorm.Open(postgres.Open(configuration.Application.DatabaseURL), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Error),
	})
	if err != nil {
		return nil, fmt.Errorf("open admin PostgreSQL connection: %w", err)
	}
	sqlDatabase, err := database.DB()
	if err != nil {
		return nil, fmt.Errorf("access admin SQL connection: %w", err)
	}
	sqlDatabase.SetMaxIdleConns(2)
	sqlDatabase.SetMaxOpenConns(10)
	sqlDatabase.SetConnMaxIdleTime(5 * time.Minute)
	sqlDatabase.SetConnMaxLifetime(30 * time.Minute)

	connectionContext, cancel := context.WithTimeout(ctx, configuration.Application.DatabaseConnectTimeout)
	defer cancel()
	if err := sqlDatabase.PingContext(connectionContext); err != nil {
		_ = sqlDatabase.Close()
		return nil, fmt.Errorf("ping admin PostgreSQL connection: %w", err)
	}
	if err := ensureBootstrapStaff(connectionContext, database, configuration); err != nil {
		_ = sqlDatabase.Close()
		return nil, err
	}

	handler, err := newHandler(database, configuration, logger)
	if err != nil {
		_ = sqlDatabase.Close()
		return nil, err
	}
	requestTimeout := configuration.Application.RequestTimeout
	return &Application{
		Server: &http.Server{
			Addr:              configuration.HTTPAddress,
			Handler:           handler,
			ReadHeaderTimeout: requestTimeout,
			ReadTimeout:       requestTimeout,
			WriteTimeout:      requestTimeout + requestTimeout/2,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    1 << 20,
		},
		database: sqlDatabase,
	}, nil
}

func newHandler(database *gorm.DB, configuration config.AdminConfig, logger *slog.Logger) (http.Handler, error) {
	panel := presets.New().
		DataOperator(gorm2op.DataOperator(database)).
		BrandTitle("Azmoon Saz").
		BrandFunc(adminBrand).
		AssetFunc(injectAdminTheme).
		ProgressBarColor("#2563eb")
	panel.HomePageFunc(func(_ *web.EventContext) (web.PageResponse, error) {
		return web.PageResponse{
			PageTitle: "Operations",
			Body:      adminHome(),
		}, nil
	})

	configureResources(panel, database)
	login := adminlogin.New(panel).
		DB(database).
		UserModel(&StaffUser{}).
		Secret(string(configuration.SessionSigningKey)).
		CookieSecure(configuration.Application.SecureCookies).
		MaxRetryCount(5).
		NoForgetPasswordLink(true).
		SessionMaxAge(int((8 * time.Hour).Seconds())).
		TOTP(true, qorlogin.TOTPConfig{Issuer: "Azmoon Saz Administration"}).
		HomeURLFunc(func(_ *http.Request, _ any) string { return "/" })
	profile := adminlogin.NewProfileBuilder(func(ctx context.Context) (*adminlogin.Profile, error) {
		event := web.MustGetEventContext(ctx)
		staff, err := currentStaff(event.R)
		if err != nil {
			return nil, err
		}
		return &adminlogin.Profile{
			ID:     fmt.Sprint(staff.ID),
			Name:   staff.DisplayName,
			Roles:  []string{string(staff.Role)},
			Status: "Signed in",
			Fields: []*adminlogin.ProfileField{{
				Name:  "Email",
				Value: staff.Account,
				Icon:  "mdi-email-outline",
			}},
		}, nil
	}, nil).
		LogoutURL(login.LogoutURL).
		DisableNotification(true)
	if err := profile.Install(panel); err != nil {
		return nil, fmt.Errorf("install admin profile: %w", err)
	}
	panel.Build()

	multiplexer := http.NewServeMux()
	multiplexer.Handle("/", panel)
	login.Mount(multiplexer)

	handler := login.Middleware()(staffGuard(login.LogoutURL, multiplexer))
	handler = adminSecurityHeaders(handler)
	handler = recoverAdminPanic(handler, logger)
	return handler, nil
}

func ensureBootstrapStaff(ctx context.Context, database *gorm.DB, configuration config.AdminConfig) error {
	var staffCount int64
	if err := database.WithContext(ctx).Model(&StaffUser{}).Count(&staffCount).Error; err != nil {
		return fmt.Errorf("count admin users: %w", err)
	}
	if staffCount > 0 {
		return nil
	}
	if configuration.BootstrapEmail == "" || configuration.BootstrapPassword == "" {
		return fmt.Errorf("admin_users is empty: APP_ADMIN_BOOTSTRAP_EMAIL and APP_ADMIN_BOOTSTRAP_PASSWORD are required to create the first super administrator")
	}
	if err := validateStaffPassword(configuration.BootstrapPassword); err != nil {
		return fmt.Errorf("validate bootstrap administrator password: %w", err)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(configuration.BootstrapPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash bootstrap administrator password: %w", err)
	}
	now := time.Now().UTC()
	staff := &StaffUser{
		UserPass: qorlogin.UserPass{
			Account:       canonicalStaffAccount(configuration.BootstrapEmail),
			Password:      string(passwordHash),
			PassUpdatedAt: fmt.Sprint(now.UnixNano()),
		},
		DisplayName: "Initial administrator",
		Role:        StaffRoleSuperAdmin,
		IsActive:    true,
	}
	if err := database.WithContext(ctx).Create(staff).Error; err != nil {
		return fmt.Errorf("create bootstrap administrator: %w", err)
	}
	return nil
}

// Close releases the admin process's independent SQL connection pool.
func (application *Application) Close() error {
	if application == nil || application.database == nil {
		return nil
	}
	return application.database.Close()
}
