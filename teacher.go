package main

import (
	"net/http"
	"strconv"
	"strings"

	"minilms/internal/sqlite"
)

func (a *App) teacherDashboard(w http.ResponseWriter, r *http.Request, session *Session) {
	modules, err := a.store.modules(true)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "teacher_dashboard.html", Page{Modules: modules}, http.StatusOK)
}

func (a *App) createModule(w http.ResponseWriter, r *http.Request, session *Session) {
	a.moduleForm(w, r, session, nil)
}

func (a *App) editModule(w http.ResponseWriter, r *http.Request, session *Session) {
	if module := a.findModule(w, r, session); module != nil {
		a.moduleForm(w, r, session, module)
	}
}

func (a *App) moduleForm(w http.ResponseWriter, r *http.Request, session *Session, module *Module) {
	if r.Method == http.MethodPost {
		title := strings.TrimSpace(r.PostForm.Get("title"))
		lecture := strings.TrimSpace(r.PostForm.Get("lecture"))
		threshold, _ := strconv.Atoi(r.PostForm.Get("pass_percent"))
		switch {
		case !withinLength(title, 1, 120):
			a.sessions.addFlash(session, "danger", "Введите название длиной до 120 символов.")
		case threshold < 1 || threshold > 100:
			a.sessions.addFlash(session, "danger", "Укажите целый проходной процент от 1 до 100.")
		default:
			document, err := readDocument(r)
			switch {
			case err != nil:
				a.sessions.addFlash(session, "danger", err.Error())
			case lecture == "" && document == nil && (module == nil || module.Filename == ""):
				a.sessions.addFlash(session, "danger", "Введите текст лекции или прикрепите файл.")
			default:
				var id int
				var err error
				message := "Черновик сохранён. Добавьте вопросы и опубликуйте модуль."
				if module == nil {
					id, err = a.store.createModule(title, lecture, threshold, document)
				} else {
					id = module.ID
					err = a.store.updateModule(id, title, lecture, threshold, document)
					message = "Изменения сохранены."
				}
				if err != nil {
					a.fail(w, session, err)
					return
				}
				a.sessions.addFlash(session, "success", message)
				redirect(w, r, teacherModuleURL(id))
				return
			}
		}
	}
	form := r.PostForm
	if r.Method != http.MethodPost && module != nil {
		form = map[string][]string{"title": {module.Title}, "lecture": {module.Lecture}, "pass_percent": {strconv.Itoa(module.PassPercent)}}
	}
	a.render(w, session, "module_form.html", Page{Module: module, Form: form}, http.StatusOK)
}

func teacherModuleURL(id int) string {
	return "/teacher/modules/" + strconv.Itoa(id)
}

func (a *App) deleteModule(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	if r.Method != http.MethodPost {
		a.render(w, session, "module_delete.html", Page{Module: module}, http.StatusOK)
		return
	}
	if r.PostForm.Get("confirm") != "delete" {
		a.showError(w, session, http.StatusBadRequest, "Подтвердите удаление на странице модуля.")
		return
	}
	if err := a.store.removeModule(module.ID); err != nil {
		a.fail(w, session, err)
		return
	}
	a.sessions.addFlash(session, "success", "Модуль удалён.")
	redirect(w, r, "/teacher")
}

func (a *App) updateModuleAccess(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	closed, err := strconv.Atoi(r.PostForm.Get("closed"))
	if err != nil || (closed != 0 && closed != 1) {
		a.showError(w, session, http.StatusBadRequest, "Выберите доступ к модулю.")
		return
	}
	// Keep both columns for compatibility with existing databases.
	_, err = a.store.Exec(`INSERT INTO module_access (module_id, lecture_closed, quiz_closed)
		VALUES (?, ?, ?) ON CONFLICT(module_id) DO UPDATE
		SET lecture_closed = excluded.lecture_closed, quiz_closed = excluded.quiz_closed`, module.ID, closed, closed)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	message := "Модуль открыт."
	if closed == 1 {
		message = "Модуль временно закрыт."
	}
	a.sessions.addFlash(session, "success", message)
	redirect(w, r, teacherModuleURL(module.ID))
}

func (a *App) teacherModule(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	question, options := "", make([]Option, 2)
	if r.Method == http.MethodPost {
		var message string
		question, options, message = questionForm(r)
		if message != "" {
			a.sessions.addFlash(session, "danger", message)
		} else {
			err := a.store.Transaction(func(tx sqlite.Tx) error {
				return saveQuestion(tx, module.ID, question, options)
			})
			if err != nil {
				a.fail(w, session, err)
				return
			}
			a.sessions.addFlash(session, "success", "Вопрос добавлен.")
			redirect(w, r, teacherModuleURL(module.ID))
			return
		}
	}
	questions, err := a.store.questions(module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "teacher_module.html", Page{Module: module, Questions: questions, QuestionText: question, QuestionOptions: options}, http.StatusOK)
}

func questionError(text string, options []Option) string {
	if !withinLength(text, 1, 500) {
		return "Введите вопрос длиной до 500 символов."
	}
	seen := make(map[string]bool, len(options))
	marked := false
	for _, option := range options {
		if !withinLength(option.Text, 1, 250) {
			return "Заполните все варианты. Каждый может содержать до 250 символов."
		}
		key := normalizeUsername(option.Text)
		if seen[key] {
			return "Варианты ответа должны различаться."
		}
		seen[key] = true
		marked = marked || option.Correct
	}
	if !marked {
		return "Поставьте галочку рядом хотя бы с одним правильным вариантом."
	}
	return ""
}

func (a *App) grades(w http.ResponseWriter, r *http.Request, session *Session) {
	total, err := a.store.Query("SELECT count(DISTINCT module_id) FROM questions WHERE module_id NOT IN (SELECT module_id FROM module_drafts)")
	if err != nil {
		a.fail(w, session, err)
		return
	}
	rows, err := a.store.Query(`SELECT u.id, u.username, COALESCE(SUM(p.passed), 0),
		COUNT(p.module_id), COALESCE(SUM(p.attempts), 0), c.full_name, c.group_name
		FROM users u JOIN course_members c ON c.student_id = u.id
		LEFT JOIN progress p ON p.student_id = u.id
		WHERE u.role = ? GROUP BY u.id, u.username, c.full_name, c.group_name
		ORDER BY c.group_name, c.full_name, u.username`, studentRole)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	grades := make([]GradeRow, 0, len(rows))
	for _, row := range rows {
		grades = append(grades, GradeRow{ID: row.Int(0), Username: row.Text(1), Passed: row.Int(2),
			Attempted: row.Int(3), Attempts: row.Int(4), FullName: row.Text(5), GroupName: row.Text(6)})
	}
	a.render(w, session, "grades.html", Page{TotalTests: total[0].Int(0), Grades: grades}, http.StatusOK)
}

func (a *App) findStudent(w http.ResponseWriter, r *http.Request, session *Session) *GradeRow {
	id, err := strconv.Atoi(r.PathValue("student"))
	if err != nil || id < 1 {
		a.showError(w, session, http.StatusNotFound, "Студент не найден.")
		return nil
	}
	rows, err := a.store.Query(`SELECT u.username, c.full_name, c.group_name
		FROM users u JOIN course_members c ON c.student_id=u.id WHERE u.id = ? AND u.role = ?`, id, studentRole)
	if err != nil {
		a.fail(w, session, err)
		return nil
	}
	if len(rows) == 0 {
		a.showError(w, session, http.StatusNotFound, "Студент не найден.")
		return nil
	}
	return &GradeRow{ID: id, Username: rows[0].Text(0), FullName: rows[0].Text(1), GroupName: rows[0].Text(2)}
}

func (a *App) studentGrades(w http.ResponseWriter, r *http.Request, session *Session) {
	student := a.findStudent(w, r, session)
	if student == nil {
		return
	}
	rows, err := a.store.studentModuleRows(student.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	total := 0
	for _, row := range rows {
		if row.QuestionCount > 0 {
			total++
		}
	}
	a.render(w, session, "student_grades.html", Page{Student: student, ModuleRows: rows, Profile: summarizeProfile(rows), TotalTests: total}, http.StatusOK)
}

func (a *App) removeStudent(w http.ResponseWriter, r *http.Request, session *Session) {
	student := a.findStudent(w, r, session)
	if student == nil {
		return
	}
	if r.Method != http.MethodPost {
		a.render(w, session, "student_remove.html", Page{Student: student}, http.StatusOK)
		return
	}
	if r.PostForm.Get("confirm") != "remove" {
		a.showError(w, session, http.StatusBadRequest, "Подтвердите удаление студента из курса.")
		return
	}
	if _, err := a.store.Exec("DELETE FROM course_members WHERE student_id = ?", student.ID); err != nil {
		a.fail(w, session, err)
		return
	}
	a.sessions.addFlash(session, "success", "Студент удалён из курса.")
	redirect(w, r, "/teacher/grades")
}

func (a *App) studentAttemptHistory(w http.ResponseWriter, r *http.Request, session *Session) {
	student := a.findStudent(w, r, session)
	if student == nil {
		return
	}
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	attempts, legacy, err := a.store.attemptHistory(student.ID, module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "quiz_history.html", Page{Student: student, Module: module, Attempts: attempts, LegacyAttempts: legacy}, http.StatusOK)
}
