package main

import (
	"embed"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"minilms/internal/desktop"
	"minilms/internal/sqlite"
)

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed static/*.css static/*.js
var staticFiles embed.FS

// The release build sets this to "desktop" and hides the console window.
var defaultMode = "web"
var defaultDemoLogin = "off"

type App struct {
	demoLogin bool
	store     Store
	templates map[string]*template.Template
	sessions  SessionStore
}

func main() {
	address := flag.String("addr", "127.0.0.1:5000", "адрес сервера")
	dbPath := flag.String("db", "", "путь к SQLite")
	seed := flag.Bool("seed", false, "добавить демонстрационные данные и выйти")
	showWindow := flag.Bool("desktop", defaultMode == "desktop", "открыть окно Windows")
	demoLogin := flag.Bool("demo-login", defaultDemoLogin == "on", "быстрый вход в демонстрационные аккаунты")
	flag.Parse()

	if err := run(*address, *dbPath, *seed, *showWindow, *demoLogin); err != nil {
		if *showWindow {
			desktop.Alert("Мини-LMS", err.Error())
		}
		log.Fatal(err)
	}
}

func run(address, dbPath string, seed, showWindow, demoLogin bool) error {
	if dbPath == "" {
		dbPath = filepath.Join("instance", "lms.db")
		if showWindow && defaultMode == "desktop" {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			for _, part := range strings.Split(filepath.ToSlash(exe), "/") {
				name := strings.ToLower(part)
				if strings.HasPrefix(name, "rar$") && strings.HasSuffix(name, ".rartemp") {
					return fmt.Errorf("Приложение открыто из архива WinRAR. Извлеките всю папку и запускайте MiniLMS.exe из неё. Для проверки двух ролей дважды откройте один и тот же файл")
				}
			}
			dbPath = filepath.Join(filepath.Dir(exe), dbPath)
		}
	}
	info, err := os.Stat(dbPath)
	newDatabase := os.IsNotExist(err) || err == nil && info.Size() == 0
	if err != nil && !newDatabase {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0750); err != nil {
		return err
	}
	db, err := sqlite.Open(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	store := Store{db}
	if err := store.init(); err != nil {
		return err
	}
	if seed || showWindow && newDatabase {
		if err := store.seed(); err != nil {
			return err
		}
	}
	if seed || (showWindow && demoLogin && newDatabase) {
		if err := store.enrollDemoStudent(); err != nil {
			return err
		}
	}
	if seed {
		fmt.Println("Демонстрационные данные готовы.")
		return nil
	}
	app, err := newApp(store)
	if err != nil {
		return err
	}
	app.demoLogin = showWindow && demoLogin
	server := &http.Server{
		Addr: address, Handler: app.routes(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second,
		IdleTimeout: 90 * time.Second,
	}
	if showWindow {
		return openDesktop(server)
	}
	log.Printf("Мини-LMS запущена: http://%s/", address)
	return server.ListenAndServe()
}

func openDesktop(server *http.Server) error {
	// Pick a free local port. The application is never exposed to the network.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "Недопустимый адрес.", http.StatusBadRequest)
			return
		}
		handler.ServeHTTP(w, r)
	})
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("Локальный сервер: %v", err)
		}
	}()
	defer server.Close()
	log.Printf("Окно мини-LMS: http://%s/", host)
	return desktop.Open("http://" + host + "/")
}

func newApp(store Store) (*App, error) {
	app := &App{
		store: store, templates: make(map[string]*template.Template),
		// Cookies are shared across localhost ports in the desktop WebView profile.
		sessions: SessionStore{entries: make(map[string]*Session), cookie: "mini_lms_session_" + randomToken()},
	}
	names, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if name == "templates/base.html" {
			continue
		}
		page, err := template.New("base.html").Funcs(template.FuncMap{
			"inc":         func(i int) int { return i + 1 },
			"optionLimit": func() int { return maxQuestionOptions },
		}).ParseFS(templateFiles, "templates/base.html", name)
		if err != nil {
			return nil, err
		}
		app.templates[path.Base(name)] = page
	}
	return app, nil
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	a.route(mux, "GET /{$}", "", a.home)
	a.route(mux, "GET /login", "", a.login)
	a.route(mux, "POST /login", "", a.login)
	if a.demoLogin {
		a.route(mux, "POST /login/demo", "", a.loginDemo)
	}
	a.route(mux, "GET /register", "", a.register)
	a.route(mux, "POST /register", "", a.register)
	a.route(mux, "POST /logout", "signed-in", a.logout)
	a.route(mux, "GET /join", studentAccount, a.joinCourse)
	a.route(mux, "POST /join", studentAccount, a.joinCourse)
	a.route(mux, "GET /modules", studentRole, a.studentModules)
	a.route(mux, "GET /profile", studentRole, a.studentProfile)
	a.route(mux, "GET /modules/{id}", studentRole, a.lecture)
	a.route(mux, "GET /modules/{id}/preview", studentRole, a.lecturePreview)
	a.route(mux, "GET /modules/{id}/file", studentRole, a.lectureDocument)
	a.route(mux, "GET /modules/{id}/quiz", studentRole, a.quiz)
	a.route(mux, "POST /modules/{id}/quiz", studentRole, a.quiz)
	a.route(mux, "POST /modules/{id}/quiz/draft", studentRole, a.saveQuizDraft)
	a.route(mux, "GET /modules/{id}/attempts", studentRole, a.quizHistory)
	a.route(mux, "GET /modules/{id}/access", studentRole, a.studentAccess)
	a.route(mux, "GET /modules/{id}/lecture-access", studentRole, a.lectureAccess)
	a.route(mux, "GET /teacher", teacherRole, a.teacherDashboard)
	a.route(mux, "GET /teacher/course", teacherRole, a.courseSettings)
	a.route(mux, "POST /teacher/course", teacherRole, a.courseSettings)
	a.route(mux, "GET /teacher/modules/new", teacherRole, a.createModule)
	a.route(mux, "POST /teacher/modules/new", teacherRole, a.createModule)
	a.route(mux, "GET /teacher/modules/{id}", teacherRole, a.teacherModule)
	a.route(mux, "POST /teacher/modules/{id}", teacherRole, a.teacherModule)
	a.route(mux, "GET /teacher/modules/{id}/edit", teacherRole, a.editModule)
	a.route(mux, "POST /teacher/modules/{id}/edit", teacherRole, a.editModule)
	a.route(mux, "POST /teacher/modules/{id}/publish", teacherRole, a.publishModule)
	a.route(mux, "POST /teacher/modules/{id}/access", teacherRole, a.updateModuleAccess)
	a.route(mux, "POST /teacher/modules/{id}/quiz-settings", teacherRole, a.updateQuizSettings)
	a.route(mux, "GET /teacher/modules/{id}/delete", teacherRole, a.deleteModule)
	a.route(mux, "POST /teacher/modules/{id}/delete", teacherRole, a.deleteModule)
	a.route(mux, "GET /teacher/modules/{id}/questions/{question}/edit", teacherRole, a.editQuestion)
	a.route(mux, "POST /teacher/modules/{id}/questions/{question}/edit", teacherRole, a.editQuestion)
	a.route(mux, "POST /teacher/modules/{id}/file", teacherRole, a.uploadDocument)
	a.route(mux, "GET /teacher/grades", teacherRole, a.grades)
	a.route(mux, "GET /teacher/grades/{student}", teacherRole, a.studentGrades)
	a.route(mux, "GET /teacher/grades/{student}/remove", teacherRole, a.removeStudent)
	a.route(mux, "POST /teacher/grades/{student}/remove", teacherRole, a.removeStudent)
	a.route(mux, "GET /teacher/grades/{student}/modules/{id}/attempts", teacherRole, a.studentAttemptHistory)
	for _, name := range []string{"bootstrap.min.css", "app.css", "theme.js", "question_editor.js", "quiz_draft.js"} {
		mux.HandleFunc("GET /static/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, staticFiles, "static/"+name)
		})
	}
	a.route(mux, "/", "", func(w http.ResponseWriter, r *http.Request, session *Session) {
		a.showError(w, session, http.StatusNotFound, "Эта страница не найдена.")
	})
	return mux
}
