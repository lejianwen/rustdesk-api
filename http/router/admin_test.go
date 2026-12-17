package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/sirupsen/logrus"
	"golang.org/x/text/language"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRustdeskCommandRoutesRequireAdmin(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.UserToken{}, &model.ServerCmd{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB, oldConfig, oldService := service.DB, service.Config, service.AllService
	oldLocalizer, oldLogger := global.Localizer, global.Logger
	t.Cleanup(func() {
		service.DB, service.Config, service.AllService = oldDB, oldConfig, oldService
		global.Localizer, global.Logger = oldLocalizer, oldLogger
	})
	service.DB = db
	service.Config = &config.Config{App: config.App{TokenExpire: 168 * time.Hour}}
	service.AllService = &service.Service{
		UserService:      &service.UserService{},
		ServerCmdService: &service.ServerCmdService{},
	}
	bundle := i18n.NewBundle(language.English)
	if err := bundle.AddMessages(language.English,
		&i18n.Message{ID: "NeedLogin", Other: "Login required"},
		&i18n.Message{ID: "NoAccess", Other: "Access denied"},
		&i18n.Message{ID: "ParamsError", Other: "Invalid parameters"},
	); err != nil {
		t.Fatal(err)
	}
	global.Localizer = func(lang string) *i18n.Localizer { return i18n.NewLocalizer(bundle, lang) }
	global.Logger = logrus.New()

	admin, regular := true, false
	for _, entry := range []struct {
		username string
		token    string
		isAdmin  *bool
	}{
		{"admin", "admin-token", &admin},
		{"user", "user-token", &regular},
	} {
		user := model.User{Username: entry.username, IsAdmin: entry.isAdmin, Status: model.COMMON_STATUS_ENABLE}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		token := model.UserToken{UserId: user.Id, Token: entry.token, ExpiredAt: time.Now().Add(168 * time.Hour).Unix()}
		if err := db.Create(&token).Error; err != nil {
			t.Fatal(err)
		}
	}

	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	engine := gin.New()
	group := engine.Group("/api/admin", middleware.BackendUserAuth())
	RustdeskCmdBind(group)
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/admin/rustdesk/sendCmd"},
		{http.MethodGet, "/api/admin/rustdesk/cmdList"},
		{http.MethodPost, "/api/admin/rustdesk/cmdDelete"},
		{http.MethodPost, "/api/admin/rustdesk/cmdCreate"},
	}
	for _, route := range routes {
		for _, user := range []struct {
			name  string
			token string
			code  int
		}{
			{"anonymous", "", 403},
			{"regular", "user-token", 403},
			{"admin", "admin-token", 101},
		} {
			t.Run(route.path+"/"+user.name, func(t *testing.T) {
				expected := user.code
				if user.name == "admin" && route.method == http.MethodGet {
					expected = 0
				}
				req := httptest.NewRequest(route.method, route.path, strings.NewReader("{"))
				req.Header.Set("api-token", user.token)
				req.Header.Set("Content-Type", "application/json")
				recorder := httptest.NewRecorder()
				engine.ServeHTTP(recorder, req)
				var result response.Response
				if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
					t.Fatalf("invalid response: %s: %v", recorder.Body.String(), err)
				}
				if result.Code != expected {
					t.Errorf("got response code %d, want %d: %s", result.Code, expected, recorder.Body.String())
				}
			})
		}
	}
}
