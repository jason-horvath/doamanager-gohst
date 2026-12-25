package routes

import (
	"context"
	"database/sql"
	"encoding/json"
	appConfig "gohst/app/config"
	"gohst/app/models"
	"gohst/app/services"
	"gohst/internal/config"
	"gohst/internal/render"
	"gohst/internal/session"
	"gohst/internal/utils"
	"gohst/views/layouts"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

type fixtureAccounts struct{ account models.StaffAccount }

func (f *fixtureAccounts) FindByEmail(_ context.Context, email string) (models.StaffAccount, error) {
	if email != f.account.Email {
		return models.StaffAccount{}, sql.ErrNoRows
	}
	return f.account, nil
}
func (f *fixtureAccounts) FindByID(_ context.Context, id int64) (models.StaffAccount, error) {
	if id != f.account.ID {
		return models.StaffAccount{}, sql.ErrNoRows
	}
	return f.account, nil
}
func TestPublicIndexAndAuthenticatedWorkspace(t *testing.T) {
	t.Setenv("APP_ENV_KEY", "development")
	t.Setenv("SESSION_STORE", "file")
	t.Setenv("SESSION_FILE_PATH", t.TempDir())
	t.Setenv("RATE_LIMIT_ENABLED", "false")
	config.RegisterAppConfig(appConfig.InitAppConfig())
	config.InitConfig(".test-no-env")
	session.Init()
	render.RegisterLayout("layouts/default", layouts.Default)
	render.RegisterLayout("layouts/auth", layouts.Auth)
	render.RegisterLayout("layouts/workspace", layouts.Workspace)
	hash, err := utils.HashPassword("test-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	repo := &fixtureAccounts{models.StaffAccount{ID: 42, FirstName: "Fixture", LastName: "User", Email: "fixture@example.test", PasswordHash: hash, Active: true, Role: "admin"}}
	service, err := services.NewAccountService(repo)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewAppRouter(service, services.NewDirectoryService(fixtureDirectory{}), services.NewCampaignService(fixtureCampaigns{}), services.NewCRMService(fixtureCRM{}), services.NewActivityService(nil, nil), services.NewVendorService(nil, service, serverOriginForTest()), services.NewRFPService(nil), services.NewNoteService(fixtureNotes{}), services.NewCampaignContactService(fixtureCampaignContacts{})).SetupRoutes())
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := client.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}
	resp, body := get("/")
	if resp.StatusCode != 200 || !strings.Contains(body, "All together.") || strings.Contains(body, "login.ts") {
		t.Fatal("public index was gated or loaded login code")
	}
	resp, _ = get("/dashboard")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/auth/login?next=%2Fdashboard" {
		t.Fatal("workspace did not require dedicated sign-in")
	}
	resp, body = get("/api/v1/account")
	if resp.StatusCode != 401 || !json.Valid([]byte(body)) {
		t.Fatal("API returned a login page instead of 401 JSON")
	}
	for _, path := range []string{"/api/v1/companies/vendors", "/api/v1/companies/agencies", "/api/v1/companies/clients", "/contacts/4/quick-edit"} {
		resp, body = get(path)
		if resp.StatusCode != 401 || !json.Valid([]byte(body)) {
			t.Fatalf("relationship route %s did not require staff: %d", path, resp.StatusCode)
		}
	}
	for _, path := range []string{"/api/v1/campaigns/101/formats", "/api/v1/activity", "/api/v1/activity/types", "/api/v1/activity/entities/document/3", "/api/v1/campaigns/101/activity", "/api/v1/notifications", "/api/v1/notifications/settings", "/api/v1/notifications/count", "/api/v1/vendor-access", "/api/v1/portal/companies", "/api/v1/portal/account", "/api/v1/campaigns/101/contacts", "/api/v1/campaigns/101/contacts/history", "/api/v1/campaigns/101/notes", "/api/v1/campaigns/101/notes/501", "/api/v1/campaigns/101/notes/501/history", "/api/v1/campaigns/101/rfp", "/api/v1/campaigns/101/rfp/vendors/12", "/api/v1/portal/companies/12/rfps", "/api/v1/portal/companies/12/rfps/99"} {
		resp, body = get(path)
		if resp.StatusCode != 401 || !json.Valid([]byte(body)) {
			t.Fatalf("activity route %s did not require staff: %d", path, resp.StatusCode)
		}
	}
	resp, _ = get("/auth/register")
	if resp.StatusCode != 404 {
		t.Fatal("public registration enabled")
	}
	_, body = get("/auth/login?next=https://outside.test")
	if !strings.Contains(body, `value="/dashboard"`) {
		t.Fatal("unsafe return URL preserved")
	}
	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(body)
	if len(token) != 2 {
		t.Fatal("CSRF input missing")
	}
	resp, err = client.PostForm(server.URL+"/auth/login", url.Values{"email": {"fixture@example.test"}, "password": {"test-password-long-enough"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("CSRF-less login accepted")
	}
	root, _ := url.Parse(server.URL)
	before := jar.Cookies(root)[0].Value
	resp, err = client.PostForm(server.URL+"/auth/login", url.Values{"email": {"FIXTURE@example.test"}, "password": {"test-password-long-enough"}, "csrf_token": {token[1]}, "next": {"/dashboard"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/dashboard" {
		t.Fatal("login did not return to workspace")
	}
	if after := jar.Cookies(root)[0].Value; after == before {
		t.Fatal("session did not rotate")
	}
	_, body = get("/dashboard")
	if !strings.Contains(body, "Welcome, Fixture.") {
		t.Fatal("authenticated dashboard unavailable")
	}
	_, body = get("/api/v1/account")
	if !strings.Contains(body, `"email":"fixture@example.test"`) || strings.Contains(body, "password") {
		t.Fatal("account API did not use sanitized shared profile")
	}

	for _, path := range []string{"/companies", "/companies/vendors", "/companies/agencies", "/companies/clients", "/companies/7", "/contacts", "/contacts/4", "/inventory", "/inventory/9", "/account", "/campaigns", "/campaigns/101", "/campaigns/101/flights", "/campaigns/101/media", "/campaigns/101/exclusions", "/campaigns/101/contacts", "/campaigns/101/contacts/new", "/campaigns/101/contacts/history", "/campaigns/101/notes", "/campaigns/101/notes/new", "/campaigns/101/notes/501/edit", "/campaigns/101/notes/501/history", "/campaigns/101/notes/501/delete"} {
		resp, body = get(path)
		if resp.StatusCode != 200 || !strings.Contains(body, "Staff navigation") {
			t.Fatalf("directory page %s unavailable: %d", path, resp.StatusCode)
		}
	}
	for _, scope := range models.CompanyDirectories() {
		if scope.TypeID == 0 {
			continue
		}
		resp, body = get("/api/v1" + scope.Path + "?type_id=999&page=2&q=needle")
		var result struct {
			Data models.DirectoryList[models.Company] `json:"data"`
		}
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &result) != nil || result.Data.Filter.TypeID != scope.TypeID || result.Data.Filter.Page != 2 || result.Data.Filter.Query != "needle" {
			t.Fatalf("directory scope or filters lost: %s", scope.Path)
		}
	}
	resp, body = get("/contacts/4/quick-edit")
	if resp.StatusCode != 200 || !strings.Contains(body, "data-contact-form") || strings.Contains(body, "Staff navigation") || !strings.Contains(body, `name="csrf_token"`) {
		t.Fatal("quick editor must be a protected fragment with CSRF, without a layout")
	}
	resp, body = get("/api/v1/inventory?q=UNIT&page=1")
	if resp.StatusCode != 200 || !strings.Contains(body, `"unit_number":"UNIT-001"`) {
		t.Fatal("inventory API does not agree with directory data")
	}
	resp, _ = get("/api/v1/inventory?page=-1")
	if resp.StatusCode != 400 {
		t.Fatal("invalid page accepted")
	}
	resp, _ = get("/api/v1/inventory/not-a-number")
	if resp.StatusCode != 404 {
		t.Fatal("invalid resource ID accepted")
	}
	resp, _ = get("/api/v1/companies/999999")
	if resp.StatusCode != 404 {
		t.Fatal("missing company did not return JSON 404")
	}

	for _, path := range []string{"/api/v1/campaigns", "/api/v1/campaigns/101", "/api/v1/campaigns/101/flights", "/api/v1/campaigns/101/media", "/api/v1/campaigns/101/exclusions"} {
		resp, body = get(path)
		if resp.StatusCode != 200 || !json.Valid([]byte(body)) || strings.Contains(body, "privateKey") {
			t.Fatalf("campaign endpoint failed: %s %d", path, resp.StatusCode)
		}
	}
	for path, want := range map[string]int{"/api/v1/campaigns?page=-1": 400, "/api/v1/campaigns/9999": 404, "/api/v1/campaigns/101/media?state=active": 400} {
		resp, _ = get(path)
		if resp.StatusCode != want {
			t.Fatalf("campaign status for %s: %d", path, resp.StatusCode)
		}
	}
	repo.account.Role = "vendor"
	resp, _ = get("/api/v1/inventory")
	if resp.StatusCode != 403 {
		t.Fatal("vendor gained staff directory access")
	}
	resp, _ = get("/api/v1/campaigns/101")
	if resp.StatusCode != 403 {
		t.Fatal("vendor accessed campaign workspace")
	}
	repo.account.Role = "admin"

	repo.account.Active = false
	resp, _ = get("/api/v1/account")
	if resp.StatusCode != 401 {
		t.Fatal("stale session kept revoked access")
	}
}

func serverOriginForTest() string { return "http://localhost" }

func (fixtureCampaigns) Formats(context.Context, models.StaffProfile, int64) (models.CampaignFormats, error) {
	return models.CampaignFormats{}, nil
}
func (fixtureCampaigns) ChangeFormats(context.Context, models.StaffProfile, int64, models.CampaignFormatCommand) (models.CampaignFormats, error) {
	return models.CampaignFormats{}, nil
}
