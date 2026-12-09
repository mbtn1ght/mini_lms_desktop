package main

import (
	"net/http"
	"strings"
)

func (s Store) enrolled(studentID int) (bool, error) {
	rows, err := s.Query("SELECT 1 FROM course_members WHERE student_id = ?", studentID)
	return len(rows) > 0, err
}

func (s Store) studentProfileDetails(studentID int) (fullName, groupName string, err error) {
	rows, err := s.Query("SELECT full_name, group_name FROM course_members WHERE student_id = ?", studentID)
	if err != nil || len(rows) == 0 {
		return "", "", err
	}
	return rows[0].Text(0), rows[0].Text(1), nil
}

func (s Store) courseHash() (string, error) {
	rows, err := s.Query("SELECT password_hash FROM course_settings WHERE id = 1")
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].Text(0), nil
}

func (a *App) joinCourse(w http.ResponseWriter, r *http.Request, session *Session) {
	id := session.User.ID
	member, err := a.store.enrolled(id)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if member {
		redirect(w, r, "/modules")
		return
	}
	hash, err := a.store.courseHash()
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if r.Method == http.MethodPost && hash != "" {
		name := strings.Join(strings.Fields(r.PostForm.Get("full_name")), " ")
		group := strings.Join(strings.Fields(r.PostForm.Get("group_name")), " ")
		password := r.PostForm.Get("course_password")
		switch {
		case !withinLength(name, 2, 120) || !withinLength(group, 1, 40):
			a.sessions.addFlash(session, "warning", "Укажите ФИО и группу.")
		case !withinLength(password, 1, 128) || !checkPassword(password, hash):
			a.sessions.addFlash(session, "danger", "Неверный пароль курса. Уточните его у преподавателя.")
		default:
			// Compare the hash again in SQLite so a rotated password cannot enroll anyone.
			_, err = a.store.Exec(`INSERT OR IGNORE INTO course_members (student_id, full_name, group_name)
				SELECT ?, ?, ? FROM course_settings WHERE id = 1 AND password_hash = ?`, id, name, group, hash)
			if err != nil {
				a.fail(w, session, err)
				return
			}
			member, err = a.store.enrolled(id)
			if err != nil {
				a.fail(w, session, err)
				return
			}
			if member {
				a.sessions.addFlash(session, "success", "Вы вступили в курс.")
				redirect(w, r, "/modules")
				return
			}
			a.sessions.addFlash(session, "warning", "Преподаватель изменил пароль курса. Введите новый пароль.")
		}
	}
	a.render(w, session, "join_course.html", Page{Joining: true, CourseConfigured: hash != "", Form: r.PostForm}, http.StatusOK)
}

func (a *App) courseSettings(w http.ResponseWriter, r *http.Request, session *Session) {
	if r.Method == http.MethodPost {
		password := r.PostForm.Get("course_password")
		if strings.TrimSpace(password) == "" || !withinLength(password, 6, 128) {
			a.sessions.addFlash(session, "warning", "Пароль курса должен содержать от 6 до 128 символов.")
		} else {
			hash, err := hashPassword(password)
			if err == nil {
				_, err = a.store.Exec(`INSERT INTO course_settings (id, password_hash) VALUES (1, ?)
					ON CONFLICT(id) DO UPDATE SET password_hash = excluded.password_hash`, hash)
			}
			if err != nil {
				a.fail(w, session, err)
				return
			}
			a.sessions.addFlash(session, "success", "Пароль курса сохранён.")
			redirect(w, r, "/teacher/course")
			return
		}
	}
	hash, err := a.store.courseHash()
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "course_settings.html", Page{CourseConfigured: hash != ""}, http.StatusOK)
}
