package main

import (
	"net/http"
	"strconv"
	"strings"

	"minilms/internal/sqlite"
)

func (s Store) updateModule(id int, title, lecture string, threshold int, doc *Document) error {
	return s.Transaction(func(tx sqlite.Tx) error {
		if _, err := tx.Exec("UPDATE modules SET title = ?, lecture = ?, pass_percent = ? WHERE id = ?", title, lecture, threshold, id); err != nil {
			return err
		}
		if doc != nil {
			return saveDocument(tx, id, doc)
		}
		return nil
	})
}

func (a *App) publishModule(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	message := ""
	err := a.store.Transaction(func(tx sqlite.Tx) error {
		rows, err := tx.Query(`SELECT
			EXISTS(SELECT 1 FROM module_drafts WHERE module_id < ?),
			EXISTS(SELECT 1 FROM questions WHERE module_id = ?)`, module.ID, module.ID)
		if err != nil {
			return err
		}
		if !module.Draft {
			return nil
		}
		if rows[0].Int(0) == 1 {
			message = "Сначала опубликуйте предыдущий черновик, чтобы сохранить порядок курса."
			return nil
		}
		if rows[0].Int(1) == 0 {
			message = "Добавьте хотя бы один вопрос перед публикацией."
			return nil
		}
		_, err = tx.Exec("DELETE FROM module_drafts WHERE module_id = ?", module.ID)
		return err
	})
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if message != "" {
		a.sessions.addFlash(session, "warning", message)
	} else {
		a.sessions.addFlash(session, "success", "Модуль опубликован.")
	}
	redirect(w, r, teacherModuleURL(module.ID))
}

const maxQuestionOptions = 20

func questionForm(r *http.Request) (string, []Option, string) {
	question := strings.TrimSpace(r.PostForm.Get("question"))
	values := r.PostForm["option"]
	if len(values) < 2 || len(values) > maxQuestionOptions {
		return question, make([]Option, 2), "Добавьте от 2 до 20 вариантов ответа."
	}
	options := make([]Option, len(values))
	for i, value := range values {
		options[i].Text = strings.TrimSpace(value)
	}
	for _, value := range r.PostForm["correct"] {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > len(options) {
			return question, options, "Проверьте галочки рядом с правильными вариантами."
		}
		options[n-1].Correct = true
	}
	return question, options, questionError(question, options)
}

func (a *App) editQuestion(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	id, err := strconv.Atoi(r.PathValue("question"))
	if err != nil || id < 1 {
		a.showError(w, session, http.StatusNotFound, "Вопрос не найден.")
		return
	}
	questions, err := a.store.questions(module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	for _, question := range questions {
		if question.ID == id {
			a.questionEditForm(w, r, session, module, question)
			return
		}
	}
	a.showError(w, session, http.StatusNotFound, "Вопрос не найден.")
}

func (a *App) questionEditForm(w http.ResponseWriter, r *http.Request, session *Session, module *Module, question Question) {
	text, options := question.Text, question.Options
	if r.Method == http.MethodPost {
		var message string
		text, options, message = questionForm(r)
		if message != "" {
			a.sessions.addFlash(session, "danger", message)
		} else {
			err := a.store.Transaction(func(tx sqlite.Tx) error {
				if _, err := tx.Exec("UPDATE questions SET text = ? WHERE id = ?", text, question.ID); err != nil {
					return err
				}
				rows, err := tx.Query("SELECT COALESCE(MAX(id), 0) FROM options WHERE question_id = ?", question.ID)
				if err != nil {
					return err
				}
				// Allocate fresh option IDs before deleting old ones so open quiz forms
				// cannot submit an answer against a changed question.
				if err := insertOptions(tx, question.ID, options); err != nil {
					return err
				}
				_, err = tx.Exec("DELETE FROM options WHERE question_id = ? AND id <= ?", question.ID, rows[0].Int(0))
				return err
			})
			if err != nil {
				a.fail(w, session, err)
				return
			}
			a.sessions.addFlash(session, "success", "Вопрос обновлён.")
			redirect(w, r, teacherModuleURL(module.ID))
			return
		}
	}
	a.render(w, session, "teacher_module.html", Page{Module: module, QuestionEdit: question.ID, QuestionText: text, QuestionOptions: options}, http.StatusOK)
}
