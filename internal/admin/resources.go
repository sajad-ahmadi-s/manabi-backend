package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qor5/admin/v3/presets"
	"github.com/qor5/web/v3"
	v "github.com/qor5/x/v3/ui/vuetify"
	vx "github.com/qor5/x/v3/ui/vuetifyx"
	h "github.com/theplant/htmlgo"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errReadOnlyResource = errors.New("this resource is read-only")

const (
	openOrganizerProfileEvent                 = "admin_open_organizer_profile"
	grantStandardSubscriptionFromProfileEvent = "admin_grant_standard_subscription_from_profile"
)

type resourceHandlers struct {
	database *gorm.DB
}

func configureResources(panel *presets.Builder, database *gorm.DB) {
	handlers := resourceHandlers{database: database}
	configureStaffUsers(panel, handlers)
	configureAccounts(panel, handlers)
	configureSubscriptions(panel, handlers)
	configureReadOnlyResources(panel)
	panel.MenuOrder("staff-users", "accounts", "subscriptions", "exams", "attempts", "result-releases", "audit-events")
}

func configureStaffUsers(panel *presets.Builder, handlers resourceHandlers) {
	resource := panel.Model(&StaffUser{}).
		URIName("staff-users").
		Label("Staff Users")
	resource.Listing("ID", "Account", "DisplayName", "Role", "IsActive", "CreatedAt").
		SearchColumns("account", "display_name").
		RowMenu().Empty()
	resource.Editing("DisplayName", "Role", "IsActive").
		SaveFunc(handlers.saveStaffUser).
		DeleteFunc(readOnlyDelete)
	creating := resource.Editing().Creating("Account", "DisplayName", "Role", "Password")
	creating.Field("Password").ComponentFunc(passwordField)
}

func configureAccounts(panel *presets.Builder, handlers resourceHandlers) {
	resource := panel.Model(&Account{}).Label("Accounts")
	listing := resource.Listing("ID", "Email", "DisplayName", "Role", "IsActive", "CreatedAt").
		SearchColumns("email", "display_name").
		NewButtonFunc(noComponent)
	listing.RowMenu().Empty()
	listing.RowMenu().RowMenuItem("Organizer profile").
		Icon("mdi-account-details-outline").
		ComponentFunc(handlers.organizerProfileRowMenuItem)
	panel.GetWebBuilder().RegisterEventFunc(openOrganizerProfileEvent, handlers.showOrganizerProfile)
	panel.GetWebBuilder().RegisterEventFunc(grantStandardSubscriptionFromProfileEvent, handlers.grantStandardSubscriptionFromProfile)
	resource.Editing("DisplayName", "IsActive").
		SaveFunc(handlers.saveAccount).
		DeleteFunc(readOnlyDelete)
}

func configureSubscriptions(panel *presets.Builder, handlers resourceHandlers) {
	resource := panel.Model(&Subscription{}).Label("Subscriptions")
	listing := resource.Listing(
		"ID",
		"OrganizerID",
		"Status",
		"PeriodStartsAt",
		"PeriodEndsAt",
		"ActiveExamLimit",
		"MainParticipantLimit",
		"PublicationLimit",
		"StorageLimitBytes",
		"UpdatedAt",
	).SearchColumns("organizer_id", "status").NewButtonFunc(noComponent)
	listing.RowMenu().Empty()
	listing.Action("GrantStandardSubscription").
		Label("Grant standard subscription").
		ButtonColor("primary").
		DialogWidth("560").
		ComponentFunc(handlers.grantStandardSubscriptionForm).
		UpdateFunc(handlers.grantStandardSubscription)
	resource.Editing().SaveFunc(readOnlySave).DeleteFunc(readOnlyDelete)
}

func configureReadOnlyResources(panel *presets.Builder) {
	exams := panel.Model(&Exam{}).Label("Exams")
	exams.Listing("ID", "OrganizerID", "Title", "Type", "Lifecycle", "QuestionCount", "OpensAt", "ClosesAt", "ArchivedAt", "CreatedAt").
		SearchColumns("title", "organizer_id", "lifecycle")
	disableMutations(exams)

	attempts := panel.Model(&Attempt{}).Label("Attempts")
	attempts.Listing("ID", "ExamID", "StudentID", "Mode", "Status", "StartedAt", "DeadlineAt", "SubmittedAt").
		SearchColumns("exam_id", "student_id", "status")
	disableMutations(attempts)

	resultReleases := panel.Model(&ResultRelease{}).Label("Result Releases")
	resultReleases.Listing("ID", "FinalizedBy", "FinalizedAt", "CreatedAt").SearchColumns("exam_id", "finalized_by")
	disableMutations(resultReleases)

	auditEvents := panel.Model(&AuditEvent{}).Label("Audit Events")
	auditEvents.Listing("ID", "ActorID", "EventType", "SubjectType", "SubjectID", "RequestID", "SourceIP", "CreatedAt").
		SearchColumns("event_type", "subject_type", "request_id")
	disableMutations(auditEvents)
}

func disableMutations(resource *presets.ModelBuilder) {
	listing := resource.Listing().NewButtonFunc(noComponent)
	listing.RowMenu().Empty()
	listing.WrapCell(func(_ presets.CellProcessor) presets.CellProcessor {
		return func(_ *web.EventContext, cell h.MutableAttrHTMLComponent, _ string, _ any) (h.MutableAttrHTMLComponent, error) {
			return cell, nil
		}
	})
	resource.Editing().SaveFunc(readOnlySave).DeleteFunc(readOnlyDelete)
}

func noComponent(_ *web.EventContext) h.HTMLComponent {
	return nil
}

func passwordField(object any, field *presets.FieldContext, _ *web.EventContext) h.HTMLComponent {
	return vx.VXField().
		Attr(web.VField(field.Name, field.Value(object))...).
		Label(field.Label).
		Type("password").
		PasswordVisibleToggle(true).
		ErrorMessages(field.Errors...)
}

func readOnlySave(_ any, _ string, _ *web.EventContext) error {
	return errReadOnlyResource
}

func readOnlyDelete(_ any, _ string, _ *web.EventContext) error {
	return errReadOnlyResource
}

func (handlers resourceHandlers) saveStaffUser(object any, id string, event *web.EventContext) error {
	actor, err := currentSuperAdmin(event.R)
	if err != nil {
		return err
	}
	staff, ok := object.(*StaffUser)
	if !ok {
		return fmt.Errorf("save staff user: unexpected model %T", object)
	}

	if id == "" {
		return handlers.createStaffUser(event.R, actor, staff)
	}
	return handlers.updateStaffUser(event.R, actor, id, staff)
}

func (handlers resourceHandlers) createStaffUser(request *http.Request, actor *StaffUser, input *StaffUser) error {
	account := canonicalStaffAccount(input.Account)
	if !validStaffAccount(account) {
		return fmt.Errorf("staff email is invalid")
	}
	if !input.Role.Valid() {
		return fmt.Errorf("staff role is invalid")
	}
	if err := validateDisplayName(input.DisplayName); err != nil {
		return err
	}
	if err := validateStaffPassword(input.Password); err != nil {
		return err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash staff password: %w", err)
	}

	return handlers.database.WithContext(request.Context()).Transaction(func(transaction *gorm.DB) error {
		created := &StaffUser{
			UserPass:    input.UserPass,
			DisplayName: strings.TrimSpace(input.DisplayName),
			Role:        input.Role,
			IsActive:    input.IsActive,
		}
		created.Account = account
		created.Password = string(passwordHash)
		created.PassUpdatedAt = fmt.Sprint(time.Now().UTC().UnixNano())
		if err := transaction.Create(created).Error; err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("a staff user already uses this email")
			}
			return fmt.Errorf("create staff user: %w", err)
		}
		if err := recordAdminAudit(transaction, actor, "admin.staff_user_created", "admin_user", "", request); err != nil {
			return err
		}
		*input = *created
		return nil
	})
}

func (handlers resourceHandlers) updateStaffUser(request *http.Request, actor *StaffUser, id string, input *StaffUser) error {
	if !input.Role.Valid() {
		return fmt.Errorf("staff role is invalid")
	}
	if err := validateDisplayName(input.DisplayName); err != nil {
		return err
	}

	return handlers.database.WithContext(request.Context()).Transaction(func(transaction *gorm.DB) error {
		var existing StaffUser
		if err := transaction.Where("id = ?", id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("staff user was not found")
			}
			return fmt.Errorf("load staff user: %w", err)
		}
		if existing.ID == actor.ID && (input.Role != existing.Role || !input.IsActive) {
			return fmt.Errorf("you cannot remove or reduce your own administrative access")
		}
		if existing.Role == StaffRoleSuperAdmin && (input.Role != StaffRoleSuperAdmin || !input.IsActive) {
			var remaining int64
			if err := transaction.Model(&StaffUser{}).
				Where("id <> ? AND role = ? AND is_active = TRUE", existing.ID, StaffRoleSuperAdmin).
				Count(&remaining).Error; err != nil {
				return fmt.Errorf("count remaining super administrators: %w", err)
			}
			if remaining == 0 {
				return fmt.Errorf("at least one active super administrator must remain")
			}
		}
		if err := transaction.Model(&StaffUser{}).Where("id = ?", existing.ID).Updates(map[string]any{
			"display_name": strings.TrimSpace(input.DisplayName),
			"role":         input.Role,
			"is_active":    input.IsActive,
		}).Error; err != nil {
			return fmt.Errorf("update staff user: %w", err)
		}
		if err := recordAdminAudit(transaction, actor, "admin.staff_user_updated", "admin_user", "", request); err != nil {
			return err
		}
		return nil
	})
}

func (handlers resourceHandlers) saveAccount(object any, id string, event *web.EventContext) error {
	actor, err := currentSuperAdmin(event.R)
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("accounts must be created through the public registration flow")
	}
	account, ok := object.(*Account)
	if !ok {
		return fmt.Errorf("save account: unexpected model %T", object)
	}
	if err := validateDisplayName(account.DisplayName); err != nil {
		return err
	}

	return handlers.database.WithContext(event.R.Context()).Transaction(func(transaction *gorm.DB) error {
		result := transaction.Model(&Account{}).Where("id = ?", id).Updates(map[string]any{
			"display_name": strings.TrimSpace(account.DisplayName),
			"is_active":    account.IsActive,
		})
		if result.Error != nil {
			return fmt.Errorf("update account: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("account was not found")
		}
		if err := recordAdminAudit(transaction, actor, "admin.account_updated", "account", id, event.R); err != nil {
			return err
		}
		return nil
	})
}

const (
	standardSubscriptionActiveExamLimit      = 10
	standardSubscriptionMainParticipantLimit = 1000
	standardSubscriptionPublicationLimit     = 10
	standardSubscriptionStorageLimitBytes    = 1 << 30
	standardSubscriptionDurationDays         = 365
)

type organizerSubscriptionOption struct {
	ID    string
	Label string
}

func (handlers resourceHandlers) grantStandardSubscriptionForm(_ string, event *web.EventContext) h.HTMLComponent {
	organizers, err := handlers.activeOrganizerSubscriptionOptions(event.R.Context())
	if err != nil {
		return h.Div(h.Text("Organizers could not be loaded. Close this dialog and try again."))
	}

	return h.Div(
		h.P(h.Text("Grant the standard one-year subscription. If the organizer already has a subscription, this replaces it with a new standard period starting now.")),
		vx.VXSelect().
			Label("Organizer").
			Items(organizers).
			ItemTitle("Label").
			ItemValue("ID").
			Required(true).
			Attr(web.VField("OrganizerID", event.R.FormValue("OrganizerID"))...),
	)
}

func (handlers resourceHandlers) grantStandardSubscription(_ string, event *web.EventContext, response *web.EventResponse) error {
	actor, err := currentSuperAdmin(event.R)
	if err != nil {
		return err
	}
	organizerID := strings.TrimSpace(event.R.FormValue("OrganizerID"))
	if organizerID == "" {
		return fmt.Errorf("select an active organizer")
	}

	saved, organizer, err := handlers.grantStandardSubscriptionToOrganizer(event.R, actor, organizerID)
	if err != nil {
		return err
	}

	response.Emit(presets.NotifModelsUpdated(&Subscription{}), presets.PayloadModelsUpdated{Ids: []string{saved.ID}})
	presets.ShowMessage(response, fmt.Sprintf("Standard subscription granted to %s", organizer.Email), "success")
	return nil
}

func (handlers resourceHandlers) organizerProfileRowMenuItem(object any, id string, event *web.EventContext) h.HTMLComponent {
	account, ok := object.(*Account)
	if !ok || account.Role != "organizer" {
		return nil
	}
	if _, err := currentSuperAdmin(event.R); err != nil {
		return nil
	}

	return v.VListItem(
		web.Slot(v.VIcon("mdi-account-details-outline")).Name("prepend"),
		v.VListItemTitle(h.Text("Organizer profile")),
	).Attr("@click", web.Plaid().
		EventFunc(openOrganizerProfileEvent).
		Query(presets.ParamID, id).
		Go())
}

type organizerProfile struct {
	Account      Account
	Subscription *Subscription
	ExamCount    int64
}

func (handlers resourceHandlers) showOrganizerProfile(event *web.EventContext) (response web.EventResponse, err error) {
	if _, err := currentSuperAdmin(event.R); err != nil {
		return response, err
	}
	organizerID := strings.TrimSpace(event.R.FormValue(presets.ParamID))
	if organizerID == "" {
		return response, fmt.Errorf("organizer account is required")
	}

	profile, err := handlers.loadOrganizerProfile(event.R.Context(), organizerID)
	if err != nil {
		return response, err
	}
	response.UpdatePortals = append(response.UpdatePortals, &web.PortalUpdate{
		Name: presets.DialogPortalName,
		Body: web.Scope(
			vx.VXDialog(
				h.Div(organizerProfileComponent(profile)).Class("overflow-y-auto"),
			).
				ContentOnlyMode(true).
				ContentPadding("0 2px 9px").
				Attr("v-model", "vars.presetsDialog").
				Attr(":width", "760"),
		).VSlot("{ form }"),
	})
	response.RunScript = "setTimeout(function(){ vars.presetsDialog = true }, 100)"
	return response, nil
}

func (handlers resourceHandlers) loadOrganizerProfile(ctx context.Context, organizerID string) (organizerProfile, error) {
	var profile organizerProfile
	if err := handlers.database.WithContext(ctx).
		Where("id = ? AND role = 'organizer'", organizerID).
		First(&profile.Account).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return organizerProfile{}, fmt.Errorf("organizer account was not found")
		}
		return organizerProfile{}, fmt.Errorf("load organizer account: %w", err)
	}

	var subscription Subscription
	if err := handlers.database.WithContext(ctx).
		Where("organizer_id = ?", organizerID).
		First(&subscription).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return organizerProfile{}, fmt.Errorf("load organizer subscription: %w", err)
		}
	} else {
		profile.Subscription = &subscription
	}

	if err := handlers.database.WithContext(ctx).
		Model(&Exam{}).
		Where("organizer_id = ?", organizerID).
		Count(&profile.ExamCount).Error; err != nil {
		return organizerProfile{}, fmt.Errorf("count organizer exams: %w", err)
	}
	return profile, nil
}

func organizerProfileComponent(profile organizerProfile) h.HTMLComponent {
	subscriptionState := profileSubscriptionState(profile.Subscription, time.Now().UTC())
	subscriptionFacts := []h.HTMLComponent{
		profileFact("Subscription", subscriptionState),
		profileFact("Exams created", fmt.Sprint(profile.ExamCount)),
	}
	if profile.Subscription != nil {
		subscriptionFacts = append(subscriptionFacts,
			profileFact("Valid until", formatAdminDate(profile.Subscription.PeriodEndsAt)),
			profileFact("Active exam limit", fmt.Sprint(profile.Subscription.ActiveExamLimit)),
			profileFact("Participants per exam", fmt.Sprint(profile.Subscription.MainParticipantLimit)),
			profileFact("Publication limit", fmt.Sprint(profile.Subscription.PublicationLimit)),
			profileFact("Storage", formatStorageLimit(profile.Subscription.StorageLimitBytes)),
		)
	}

	return h.Div(
		h.Div(
			h.Div(h.Text(profile.Account.DisplayName)).Class("azmoon-profile__name"),
			h.Div(h.Text(profile.Account.Email)).Class("azmoon-profile__email"),
			h.Div(h.Text("Organizer account")).Class("mt-3 text-caption font-weight-bold text-primary"),
		).Class("azmoon-profile__header"),
		h.Div(
			h.Div(h.Text("Account and subscription")).Class("azmoon-profile__section-title"),
			h.Div(subscriptionFacts...).Class("azmoon-profile__facts"),
		).Class("pa-6"),
		v.VDivider(),
		v.VCardActions(
			v.VBtn("Close").Variant(v.VariantText).Attr("@click", presets.CloseDialogVarScript),
			v.VSpacer(),
			v.VBtn("Grant standard subscription").Color(v.ColorPrimary).Variant(v.VariantElevated).
				Attr("@click", grantStandardSubscriptionFromProfileClick(profile.Account.ID)),
		).Class("pa-4"),
	).Class("azmoon-profile")
}

func profileFact(label, value string) h.HTMLComponent {
	return h.Div(
		h.Div(h.Text(label)).Class("azmoon-profile__fact-label"),
		h.Div(h.Text(value)).Class("azmoon-profile__fact-value"),
	).Class("azmoon-profile__fact")
}

func grantStandardSubscriptionFromProfileClick(organizerID string) string {
	grantEvent := web.Plaid().
		EventFunc(grantStandardSubscriptionFromProfileEvent).
		Query("OrganizerID", organizerID).
		Go()
	return web.Plaid().
		EventFunc(presets.OpenConfirmDialog).
		Query(presets.ConfirmDialogTitleText, "Grant standard subscription").
		Query(presets.ConfirmDialogPromptText, "Replace the current subscription with a new one-year standard subscription?").
		Query(presets.ConfirmDialogConfirmEvent, grantEvent).
		Go()
}

func (handlers resourceHandlers) grantStandardSubscriptionFromProfile(event *web.EventContext) (response web.EventResponse, err error) {
	actor, err := currentSuperAdmin(event.R)
	if err != nil {
		return response, err
	}
	organizerID := strings.TrimSpace(event.R.FormValue("OrganizerID"))
	if organizerID == "" {
		return response, fmt.Errorf("organizer account is required")
	}

	saved, organizer, err := handlers.grantStandardSubscriptionToOrganizer(event.R, actor, organizerID)
	if err != nil {
		return response, err
	}
	response.Emit(presets.NotifModelsUpdated(&Subscription{}), presets.PayloadModelsUpdated{Ids: []string{saved.ID}})
	presets.ShowMessage(&response, fmt.Sprintf("Standard subscription granted to %s", organizer.Email), "success")
	web.AppendRunScripts(&response, presets.CloseDialogVarScript)
	return response, nil
}

func (handlers resourceHandlers) grantStandardSubscriptionToOrganizer(request *http.Request, actor *StaffUser, organizerID string) (Subscription, Account, error) {
	now := time.Now().UTC()
	subscription := standardSubscription(organizerID, now)
	var organizer Account
	var saved Subscription
	if err := handlers.database.WithContext(request.Context()).Transaction(func(transaction *gorm.DB) error {
		if err := transaction.Select("id", "email", "display_name").
			Where("id = ? AND role = 'organizer' AND is_active = TRUE", organizerID).
			First(&organizer).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("select an active organizer")
			}
			return fmt.Errorf("load subscription organizer: %w", err)
		}

		if err := transaction.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "organizer_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"status":                 subscription.Status,
				"period_starts_at":       subscription.PeriodStartsAt,
				"period_ends_at":         subscription.PeriodEndsAt,
				"active_exam_limit":      subscription.ActiveExamLimit,
				"main_participant_limit": subscription.MainParticipantLimit,
				"publication_limit":      subscription.PublicationLimit,
				"storage_limit_bytes":    subscription.StorageLimitBytes,
				"updated_at":             now,
			}),
		}).Create(&subscription).Error; err != nil {
			return fmt.Errorf("grant standard subscription: %w", err)
		}
		if err := transaction.Where("organizer_id = ?", organizerID).First(&saved).Error; err != nil {
			return fmt.Errorf("load granted subscription: %w", err)
		}
		if err := recordAdminAudit(transaction, actor, "admin.standard_subscription_granted", "subscription", saved.ID, request); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return Subscription{}, Account{}, err
	}
	return saved, organizer, nil
}

func profileSubscriptionState(subscription *Subscription, now time.Time) string {
	if subscription == nil {
		return "No subscription"
	}
	if subscription.Status != "active" {
		return "Inactive"
	}
	if now.Before(subscription.PeriodStartsAt) || !now.Before(subscription.PeriodEndsAt) {
		return "Outside active period"
	}
	return "Active"
}

func formatAdminDate(value time.Time) string {
	return value.UTC().Format("2 Jan 2006, 15:04 UTC")
}

func formatStorageLimit(bytes int64) string {
	if bytes == standardSubscriptionStorageLimitBytes {
		return "1 GiB"
	}
	return fmt.Sprintf("%d bytes", bytes)
}

func (handlers resourceHandlers) activeOrganizerSubscriptionOptions(ctx context.Context) ([]organizerSubscriptionOption, error) {
	var organizers []Account
	if err := handlers.database.WithContext(ctx).
		Select("id", "email", "display_name").
		Where("role = 'organizer' AND is_active = TRUE").
		Order("email ASC").
		Find(&organizers).Error; err != nil {
		return nil, fmt.Errorf("load active organizers: %w", err)
	}

	options := make([]organizerSubscriptionOption, 0, len(organizers))
	for _, organizer := range organizers {
		options = append(options, organizerSubscriptionOption{
			ID:    organizer.ID,
			Label: fmt.Sprintf("%s — %s", organizer.DisplayName, organizer.Email),
		})
	}
	return options, nil
}

func standardSubscription(organizerID string, startsAt time.Time) Subscription {
	periodStartsAt := startsAt.UTC()
	return Subscription{
		OrganizerID:          organizerID,
		Status:               "active",
		PeriodStartsAt:       periodStartsAt,
		PeriodEndsAt:         periodStartsAt.AddDate(0, 0, standardSubscriptionDurationDays),
		ActiveExamLimit:      standardSubscriptionActiveExamLimit,
		MainParticipantLimit: standardSubscriptionMainParticipantLimit,
		PublicationLimit:     standardSubscriptionPublicationLimit,
		StorageLimitBytes:    standardSubscriptionStorageLimitBytes,
	}
}

func validateDisplayName(name string) error {
	trimmed := strings.TrimSpace(name)
	if !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) < 1 || utf8.RuneCountInString(trimmed) > 120 {
		return fmt.Errorf("display name must contain 1 to 120 characters")
	}
	return nil
}

func validStaffAccount(account string) bool {
	if len(account) < 3 || len(account) > 254 {
		return false
	}
	parsed, err := mail.ParseAddress(account)
	if err != nil || parsed.Address != account {
		return false
	}
	local, domain, found := strings.Cut(account, "@")
	return found && local != "" && domain != "" && strings.Contains(domain, ".")
}

func isUniqueViolation(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) && databaseError.Code == "23505"
}
