package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"minilms/internal/sqlite"
)

func TestDemoLoginRequiresDemoAccount(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "lms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := Store{db}
	if err := store.init(); err != nil {
		t.Fatal(err)
	}
	if err := store.seed(); err != nil {
		t.Fatal(err)
	}
	app, err := newApp(store)
	if err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)
	login := func(role, wantLocation string) {
		t.Helper()
		handler := app.routes()
		page := httptest.NewRecorder()
		handler.ServeHTTP(page, httptest.NewRequest("GET", "/login", nil))
		match := token.FindStringSubmatch(page.Body.String())
		if len(match) != 2 {
			t.Fatal("CSRF token missing")
		}
		form := url.Values{"role": {role}, "csrf_token": {match[1]}}
		req := httptest.NewRequest("POST", "/login/demo", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(page.Result().Cookies()[0])
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if wantLocation == "" {
			if result.Code != http.StatusNotFound || strings.Contains(page.Body.String(), "/login/demo") {
				t.Fatalf("disabled demo login returned %d", result.Code)
			}
		} else if result.Code != http.StatusSeeOther || result.Header().Get("Location") != wantLocation {
			t.Fatalf("role %s: got %d %q, want redirect to %q", role, result.Code, result.Header().Get("Location"), wantLocation)
		}
	}
	login(teacherRole, "")
	app.demoLogin = true
	login(teacherRole, "/teacher")
	login(studentRole, "/modules")
	hash, err := hashPassword("Different-password-2026")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec("UPDATE users SET password_hash=? WHERE username=?", hash, demoTeacherName); err != nil {
		t.Fatal(err)
	}
	login(teacherRole, "/login")
}
