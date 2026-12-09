package main

import (
	"bytes"
	"log"
	"net/http"
	"net/url"
	"strconv"
)

type ModuleRow struct {
	Module
	Available         bool
	PrerequisiteTitle string
	Result            *Progress
}

func (m ModuleRow) CanOpen() bool { return m.Available && !m.Closed }

func (m ModuleRow) Status() string {
	switch {
	case m.Result != nil && m.Result.Passed:
		return "passed"
	case m.CanOpen():
		return "available"
	default:
		return "locked"
	}
}

type GradeRow struct {
	ID, Passed, Attempted, Attempts int
	Username                        string
	FullName, GroupName             string
}

type Profile struct {
	Passed, Percent int
}

type Page struct {
	Joining          bool
	CourseConfigured bool
	DemoLogin        bool
	User             *User
	CSRF             string
	Flashes          []Flash
	Form             url.Values
	Registering      bool
	Module           *Module
	QuestionEdit     int
	QuestionText     string
	QuestionOptions  []Option
	Modules          []Module
	ModuleRows       []ModuleRow
	Profile          Profile
	FilteredModules  []ModuleRow
	StartedModules   []ModuleRow
	ModuleFilter     string
	CanReadLecture   bool
	Questions        []Question
	AttemptNumber    int
	VariantToken     string
	DraftRevision    string
	DraftPosition    int
	DraftSelection   map[int]bool
	Attempts         []QuizAttempt
	LegacyAttempts   int
	Grades           []GradeRow
	TotalTests       int
	Student          *GradeRow
	FullName         string
	GroupName        string
	Progress         *Progress
	Code             int
	Message          string
}

func (a *App) render(w http.ResponseWriter, session *Session, name string, page Page, status int) {
	page.User = session.User
	page.CSRF = session.CSRF
	page.Flashes = a.sessions.takeFlashes(session)
	var result bytes.Buffer
	if err := a.templates[name].ExecuteTemplate(&result, "base.html", page); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "Не удалось показать страницу.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(result.Bytes())
}

func (a *App) showError(w http.ResponseWriter, session *Session, status int, message string) {
	a.render(w, session, "error.html", Page{Code: status, Message: message}, status)
}

func (a *App) fail(w http.ResponseWriter, session *Session, err error) {
	log.Printf("request failed: %v", err)
	a.showError(w, session, http.StatusInternalServerError, "Не удалось выполнить запрос. Попробуйте ещё раз.")
}

func (a *App) findModule(w http.ResponseWriter, r *http.Request, session *Session) *Module {
	module := a.lookupModule(w, r, session)
	if module != nil && session.User.Role == studentRole &&
		!a.checkPrerequisite(w, session, module.ID) {
		return nil
	}
	return module
}

func (a *App) lookupModule(w http.ResponseWriter, r *http.Request, session *Session) *Module {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		a.showError(w, session, http.StatusNotFound, "Эта страница не найдена.")
		return nil
	}
	module, err := a.store.module(id)
	if err != nil {
		a.fail(w, session, err)
		return nil
	}
	if module == nil || (session.User.Role == studentRole && module.Draft) {
		a.showError(w, session, http.StatusNotFound, "Этот модуль не найден.")
		return nil
	}
	return module
}

func (a *App) checkPrerequisite(w http.ResponseWriter, session *Session, moduleID int) bool {
	allowed, err := a.store.canRead(session.User.ID, moduleID)
	if err != nil {
		a.fail(w, session, err)
		return false
	}
	if !allowed {
		a.showError(w, session, http.StatusForbidden, "Сначала сдайте тест предыдущего модуля.")
	}
	return allowed
}

func (a *App) findOpenModule(w http.ResponseWriter, r *http.Request, session *Session) *Module {
	module := a.findModule(w, r, session)
	if module != nil && module.Closed {
		a.showError(w, session, http.StatusForbidden, "Преподаватель временно закрыл модуль.")
		return nil
	}
	return module
}
