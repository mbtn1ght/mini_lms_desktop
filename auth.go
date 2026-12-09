package main

import (
	"crypto/subtle"
	"errors"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"minilms/internal/sqlite"
)

const sessionDuration = 12 * time.Hour

type Flash struct{ Kind, Text string }

type Session struct {
	id, CSRF string
	User     *User
	expires  time.Time
	flashes  []Flash
}

type SessionStore struct {
	mu      sync.Mutex
	entries map[string]*Session
	cookie  string
}

func (s *SessionStore) get(w http.ResponseWriter, r *http.Request) *Session {
	if cookie, err := r.Cookie(s.cookie); err == nil {
		s.mu.Lock()
		entry := s.entries[cookie.Value]
		s.mu.Unlock()
		if entry != nil && time.Now().Before(entry.expires) {
			return entry
		}
	}
	return s.replace(w, r, nil, nil)
}

func (s *SessionStore) replace(w http.ResponseWriter, r *http.Request, old *Session, user *User) *Session {
	now := time.Now()
	entry := &Session{id: randomToken(), CSRF: randomToken(), User: user, expires: now.Add(sessionDuration)}
	s.mu.Lock()
	for key, active := range s.entries {
		if now.After(active.expires) {
			delete(s.entries, key)
		}
	}
	if old != nil {
		delete(s.entries, old.id)
	}
	s.entries[entry.id] = entry
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: s.cookie, Value: entry.id, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
	})
	return entry
}

func (s *SessionStore) addFlash(session *Session, kind, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session.flashes = append(session.flashes, Flash{Kind: kind, Text: text})
}

func (s *SessionStore) takeFlashes(session *Session) []Flash {
	s.mu.Lock()
	defer s.mu.Unlock()
	flashes := session.flashes
	session.flashes = nil
	return flashes
}

type handler func(http.ResponseWriter, *http.Request, *Session)

const studentAccount = "student-account"

func (a *App) route(mux *http.ServeMux, pattern, role string, run handler) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		session := a.sessions.get(w, r)
		if role != "" {
			if session.User == nil {
				a.sessions.addFlash(session, "warning", "Войдите, чтобы открыть эту страницу.")
				redirect(w, r, "/login")
				return
			}
			required := role
			if role == studentAccount {
				required = studentRole
			}
			if required != "signed-in" && required != session.User.Role {
				a.showError(w, session, http.StatusForbidden, "У вашей роли нет доступа к этой странице.")
				return
			}
			if role == studentRole {
				member, err := a.store.enrolled(session.User.ID)
				if err != nil {
					a.fail(w, session, err)
					return
				}
				if !member {
					redirect(w, r, "/join")
					return
				}
			}
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, maxFileSize+(1<<20))
			media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			var err error
			if media == "multipart/form-data" {
				err = r.ParseMultipartForm(1 << 20)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
			} else {
				err = r.ParseForm()
			}
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					a.showError(w, session, http.StatusRequestEntityTooLarge, "Файл лекции должен занимать не больше 10 МБ.")
				} else {
					a.showError(w, session, http.StatusBadRequest, "Не удалось прочитать форму.")
				}
				return
			}
			if subtle.ConstantTimeCompare([]byte(session.CSRF), []byte(r.PostForm.Get("csrf_token"))) != 1 {
				a.showError(w, session, http.StatusBadRequest, "Обновите страницу формы и попробуйте ещё раз.")
				return
			}
		}
		run(w, r, session)
	})
}

func redirect(w http.ResponseWriter, r *http.Request, destination string) {
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (a *App) home(w http.ResponseWriter, r *http.Request, session *Session) {
	if session.User == nil {
		redirect(w, r, "/login")
	} else if session.User.Role == teacherRole {
		redirect(w, r, "/teacher")
	} else {
		redirect(w, r, "/modules")
	}
}

func (a *App) login(w http.ResponseWriter, r *http.Request, session *Session) {
	if session.User != nil {
		a.home(w, r, session)
		return
	}
	if r.Method == http.MethodPost {
		username := normalizeUsername(r.PostForm.Get("username"))
		password := r.PostForm.Get("password")
		user, err := a.store.userByName(username)
		if err != nil {
			a.fail(w, session, err)
			return
		}
		if user != nil && utf8.RuneCountInString(password) <= 128 && checkPassword(password, user.Hash) {
			user.Hash = ""
			a.home(w, r, a.sessions.replace(w, r, session, user))
			return
		}
		a.sessions.addFlash(session, "danger", "Неверный логин или пароль.")
	}
	a.render(w, session, "auth.html", Page{Form: r.PostForm, DemoLogin: a.demoLogin}, http.StatusOK)
}

func (a *App) loginDemo(w http.ResponseWriter, r *http.Request, session *Session) {
	if session.User != nil {
		a.home(w, r, session)
		return
	}
	role := r.PostForm.Get("role")
	var name, password string
	switch role {
	case teacherRole:
		name, password = demoTeacherName, demoTeacherPassword
	case studentRole:
		name, password = demoStudentName, demoStudentPassword
	default:
		a.showError(w, session, http.StatusBadRequest, "Выберите демонстрационную роль.")
		return
	}
	user, err := a.store.userByName(name)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if user == nil || user.Role != role || !checkPassword(password, user.Hash) {
		a.sessions.addFlash(session, "warning", "Демонстрационный аккаунт недоступен. Войдите с логином и паролем.")
		redirect(w, r, "/login")
		return
	}
	user.Hash = ""
	a.home(w, r, a.sessions.replace(w, r, session, user))
}

func (a *App) register(w http.ResponseWriter, r *http.Request, session *Session) {
	if session.User != nil {
		a.home(w, r, session)
		return
	}
	if r.Method == http.MethodPost {
		username := normalizeUsername(r.PostForm.Get("username"))
		password := r.PostForm.Get("password")
		switch {
		case !withinLength(username, 3, 40):
			a.sessions.addFlash(session, "danger", "Логин должен содержать от 3 до 40 символов.")
		case !withinLength(password, 8, 128):
			a.sessions.addFlash(session, "danger", "Пароль должен содержать от 8 до 128 символов.")
		default:
			hash, err := hashPassword(password)
			id := 0
			if err == nil {
				// Public registration never uses a role supplied by the form.
				id, err = a.store.Exec("INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)",
					username, hash, studentRole)
			}
			if err == nil {
				user := &User{ID: id, Username: username, Role: studentRole}
				signedIn := a.sessions.replace(w, r, session, user)
				a.sessions.addFlash(signedIn, "success", "Аккаунт создан. Теперь вступите в курс.")
				redirect(w, r, "/join")
				return
			}
			var sqliteErr *sqlite.Error
			if !errors.As(err, &sqliteErr) || sqliteErr.Code != 19 {
				a.fail(w, session, err)
				return
			}
			a.sessions.addFlash(session, "danger", "Этот логин уже занят.")
		}
	}
	a.render(w, session, "auth.html", Page{Form: r.PostForm, Registering: true}, http.StatusOK)
}

func (a *App) logout(w http.ResponseWriter, r *http.Request, session *Session) {
	a.sessions.replace(w, r, session, nil)
	redirect(w, r, "/login")
}

func normalizeUsername(username string) string {
	username = strings.TrimSpace(username)
	var folded strings.Builder
	folded.Grow(len(username))
	for _, char := range username {
		if replacement, ok := fullCaseFold[char]; ok {
			folded.WriteString(replacement)
		} else {
			folded.WriteRune(unicode.ToLower(char))
		}
	}
	return folded.String()
}

func withinLength(value string, minimum, maximum int) bool {
	length := utf8.RuneCountInString(value)
	return length >= minimum && length <= maximum
}
