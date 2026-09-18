package admin

import (
	"github.com/qor5/web/v3"
	h "github.com/theplant/htmlgo"
)

const adminThemeCSS = `
:root {
  --azmoon-ink: #172554;
  --azmoon-primary: #2563eb;
  --azmoon-primary-dark: #1d4ed8;
  --azmoon-surface: #ffffff;
  --azmoon-background: #f4f7fb;
  --azmoon-border: #dce5f3;
}

html, body, #vt-app { background: var(--azmoon-background); color: var(--azmoon-ink); }
#vt-app > .v-card { background: var(--azmoon-background); }

.azmoon-brand { flex-wrap: nowrap; min-width: 0; padding: 4px 2px; }
.azmoon-brand__mark {
  display: inline-flex;
  flex: 0 0 auto;
  height: 36px;
  width: 36px;
}
.azmoon-brand__mark svg { display: block; height: 100%; width: 100%; }
.azmoon-brand__copy { flex: 0 0 auto; min-width: max-content; }
.azmoon-brand__title { color: #172554; font-size: 15px; font-weight: 800; letter-spacing: -.01em; line-height: 1.2; white-space: nowrap; word-break: normal; }
.azmoon-brand__subtitle { color: #64748b; font-size: 11px; font-weight: 600; letter-spacing: .04em; margin-top: 2px; text-transform: uppercase; white-space: nowrap; word-break: normal; }

#vt-app .v-navigation-drawer > .v-card {
  background: linear-gradient(180deg, #ffffff 0%, #f6f9ff 100%);
  border: 1px solid var(--azmoon-border) !important;
  border-radius: 18px !important;
  box-shadow: 0 14px 38px rgb(15 23 42 / 8%) !important;
}
#vt-app .menu-wrap { padding-top: 8px; }
#vt-app .menu-content { margin-left: 10px !important; margin-right: 10px !important; padding-right: 0 !important; }
#vt-app .menu-content .v-list-item {
  border-radius: 10px;
  color: #475569;
  margin: 3px 0;
  min-height: 42px;
}
#vt-app .menu-content .v-list-item:hover { background: #eaf1ff; color: var(--azmoon-primary-dark); }
#vt-app .menu-content .v-list-item--active {
  background: linear-gradient(90deg, #dbeafe, #eff6ff);
  color: var(--azmoon-primary-dark);
  font-weight: 700;
}
#vt-app .v-navigation-drawer .v-app-bar {
  background: transparent !important;
  border-top: 1px solid var(--azmoon-border) !important;
  min-height: 78px;
}
#vt-app .v-navigation-drawer .v-app-bar .text-secondary { color: #172554 !important; }

#vt-app .main-container { background: var(--azmoon-background); }
#vt-app .main-container > .v-app-bar { background: transparent !important; }
#vt-app .main-container > .v-app-bar .border-b { border-color: var(--azmoon-border) !important; }
#vt-app .v-toolbar-title { color: #172554; font-size: 22px !important; font-weight: 750; letter-spacing: -.02em; }

#vt-app .v-data-table,
#vt-app .v-card:not(.v-navigation-drawer .v-card) {
  border: 1px solid var(--azmoon-border);
  border-radius: 16px;
  box-shadow: 0 8px 24px rgb(15 23 42 / 5%);
}
#vt-app .v-data-table { overflow: hidden; }
#vt-app .v-data-table thead tr { background: #f8faff; }
#vt-app .v-data-table thead th { color: #334155; font-size: 12px; font-weight: 750; white-space: nowrap; }
#vt-app .v-data-table tbody tr:hover { background: #f8fbff; }
#vt-app .v-data-table tbody td { color: #475569; }

#vt-app .v-btn { border-radius: 10px; font-weight: 700; letter-spacing: 0; text-transform: none; }
#vt-app .v-btn--variant-elevated { box-shadow: 0 6px 14px rgb(37 99 235 / 22%); }
#vt-app .v-btn--variant-text:hover { background: #eff6ff; }
#vt-app .v-field__outline { --v-field-border-opacity: .85; }
#vt-app .v-field--focused .v-field__outline { --v-field-border-opacity: 1; }
#vt-app .v-text-field, #vt-app .v-select { border-radius: 10px; }
#vt-app .v-snackbar__wrapper { border-radius: 12px; box-shadow: 0 12px 30px rgb(15 23 42 / 18%); }

.azmoon-home { max-width: 1120px; padding: 8px 24px 40px; }
.azmoon-home__eyebrow { color: var(--azmoon-primary-dark); font-size: 12px; font-weight: 800; letter-spacing: .08em; text-transform: uppercase; }
.azmoon-home__title { color: #172554; font-size: 30px; font-weight: 800; letter-spacing: -.035em; line-height: 1.15; margin: 8px 0; }
.azmoon-home__lead { color: #64748b; font-size: 16px; line-height: 1.6; margin: 0; max-width: 680px; }
.azmoon-home__grid { display: grid; gap: 16px; grid-template-columns: repeat(3, minmax(0, 1fr)); margin-top: 28px; }
.azmoon-home__card { background: #fff; border: 1px solid var(--azmoon-border); border-radius: 16px; padding: 20px; }
.azmoon-home__card-title { color: #172554; font-size: 16px; font-weight: 750; margin-bottom: 8px; }
.azmoon-home__card-body { color: #64748b; font-size: 14px; line-height: 1.55; }

.azmoon-profile__header { background: linear-gradient(135deg, #eff6ff, #f0fdfa); padding: 26px; }
.azmoon-profile__name { color: #172554; font-size: 22px; font-weight: 800; letter-spacing: -.025em; }
.azmoon-profile__email { color: #64748b; margin-top: 4px; }
.azmoon-profile__section-title { color: #172554; font-size: 14px; font-weight: 800; margin-bottom: 12px; }
.azmoon-profile__facts { display: grid; gap: 12px; grid-template-columns: repeat(2, minmax(0, 1fr)); }
.azmoon-profile__fact { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 12px; }
.azmoon-profile__fact-label { color: #64748b; font-size: 11px; font-weight: 700; letter-spacing: .04em; text-transform: uppercase; }
.azmoon-profile__fact-value { color: #1e293b; font-size: 14px; font-weight: 700; margin-top: 4px; overflow-wrap: anywhere; }

@media (max-width: 760px) {
  .azmoon-home { padding: 8px 16px 28px; }
  .azmoon-home__grid, .azmoon-profile__facts { grid-template-columns: 1fr; }
  .azmoon-home__title { font-size: 26px; }
}
`

func injectAdminTheme(event *web.EventContext) {
	event.Injector.HeadHTML("<style>" + adminThemeCSS + "</style>")
}

func adminBrand(_ *web.EventContext) h.HTMLComponent {
	return h.Div(
		h.Div(h.RawHTML(`
<svg viewBox="0 0 200 200" aria-hidden="true" focusable="false" xmlns="http://www.w3.org/2000/svg">
  <circle cx="100" cy="100" r="100" fill="#2563eb"/>
  <g fill="none" stroke="#ffffff" stroke-linecap="butt" stroke-linejoin="round" stroke-width="9">
    <path d="M83 112C16 112 14 28 74 28H180"/>
    <path d="M83 87C49 87 52 53 75 53H153"/>
    <path d="M117 88C184 88 186 172 126 172H20"/>
    <path d="M117 113C151 113 148 147 125 147H47"/>
  </g>
</svg>`)).Class("azmoon-brand__mark"),
		h.Div(
			h.Div(h.Text("Azmoon Saz")).Class("azmoon-brand__title"),
			h.Div(h.Text("Operations")).Class("azmoon-brand__subtitle"),
		).Class("azmoon-brand__copy"),
	).Class("azmoon-brand d-flex align-center ga-3")
}

func adminHome() h.HTMLComponent {
	return h.Div(
		h.Div(h.Text("INTERNAL ADMINISTRATION")).Class("azmoon-home__eyebrow"),
		h.H1("Operate Azmoon Saz with confidence").Class("azmoon-home__title"),
		h.P(h.Text("Manage staff access, organizer accounts, subscriptions, and operational records from one protected workspace.")).Class("azmoon-home__lead"),
		h.Div(
			h.Div(
				h.Div(h.Text("Organizer access")).Class("azmoon-home__card-title"),
				h.Div(h.Text("Open an organizer profile from Accounts to review their access and grant the standard subscription without entering limits by hand.")).Class("azmoon-home__card-body"),
			).Class("azmoon-home__card"),
			h.Div(
				h.Div(h.Text("Subscription control")).Class("azmoon-home__card-title"),
				h.Div(h.Text("Use the standard subscription workflow for a consistent one-year plan with a complete audit trail.")).Class("azmoon-home__card-body"),
			).Class("azmoon-home__card"),
			h.Div(
				h.Div(h.Text("Safe operations")).Class("azmoon-home__card-title"),
				h.Div(h.Text("Exams, attempts, results, and audit events remain read-only so administration cannot bypass public product workflows.")).Class("azmoon-home__card-body"),
			).Class("azmoon-home__card"),
		).Class("azmoon-home__grid"),
	).Class("azmoon-home")
}
