package main

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"

	"minilms/internal/sqlite"
)

type QuizVariant struct {
	Token          string
	Questions      []Question
	Threshold      int
	Number         int
	DraftRevision  string
	DraftPosition  int
	DraftSelection map[int]bool
}

var errEmptyBank = errors.New("quiz bank is empty")

func loadVariant(reader sqlReader, studentID, moduleID int) (*QuizVariant, error) {
	rows, err := reader.Query(`SELECT v.token, v.questions, v.threshold, COALESCE(p.attempts, 0) + 1,
		CAST(COALESCE(d.revision, 0) AS TEXT), COALESCE(d.answers, '[]'), COALESCE(d.position, 0)
		FROM quiz_variants v LEFT JOIN progress p ON p.student_id = v.student_id AND p.module_id = v.module_id
		LEFT JOIN quiz_drafts d ON d.student_id = v.student_id AND d.module_id = v.module_id
		WHERE v.student_id = ? AND v.module_id = ?`, studentID, moduleID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	variant := &QuizVariant{Token: rows[0].Text(0), Threshold: rows[0].Int(2), Number: rows[0].Int(3)}
	if err := json.Unmarshal([]byte(rows[0].Text(1)), &variant.Questions); err != nil {
		return nil, err
	}
	var answers []int
	if err := json.Unmarshal([]byte(rows[0].Text(5)), &answers); err != nil {
		return nil, err
	}
	variant.DraftRevision = rows[0].Text(4)
	variant.DraftPosition = rows[0].Int(6)
	variant.DraftSelection = make(map[int]bool, len(answers))
	for _, id := range answers {
		variant.DraftSelection[id] = true
	}
	return variant, nil
}

func (s Store) startVariant(studentID, moduleID int) (*QuizVariant, error) {
	var variant *QuizVariant
	err := s.Transaction(func(tx sqlite.Tx) error {
		rows, err := tx.Query(`SELECT m.pass_percent, COALESCE(c.question_limit, 0),
			COALESCE(a.lecture_closed OR a.quiz_closed, 0), COALESCE(p.best_percent, -1), COALESCE(p.attempts, 0) + 1
			FROM modules m
			LEFT JOIN quiz_settings c ON c.module_id = m.id
			LEFT JOIN module_access a ON a.module_id = m.id
			LEFT JOIN progress p ON p.module_id = m.id AND p.student_id = ?
			WHERE m.id = ?`, studentID, moduleID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errVariantExpired
		}
		if rows[0].Int(2) == 1 {
			return errModuleClosed
		}
		if rows[0].Int(3) == 100 {
			return errPerfectScore
		}
		variant, err = loadVariant(tx, studentID, moduleID)
		if err != nil || variant != nil {
			return err
		}
		questions, err := moduleQuestions(tx, moduleID)
		if err != nil {
			return err
		}
		if len(questions) == 0 {
			return errEmptyBank
		}
		rand.Shuffle(len(questions), func(i, j int) { questions[i], questions[j] = questions[j], questions[i] })
		if limit := rows[0].Int(1); limit > 0 && limit < len(questions) {
			questions = questions[:limit]
		}
		variant = &QuizVariant{Token: randomToken(), Questions: questions, Threshold: rows[0].Int(0), Number: rows[0].Int(4)}
		data, err := json.Marshal(questions)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO quiz_variants (student_id, module_id, token, questions, threshold)
			VALUES (?, ?, ?, ?, ?)`, studentID, moduleID, variant.Token, string(data), variant.Threshold)
		return err
	})
	return variant, err
}

var errInvalidDraft = errors.New("invalid draft answers")

func (a *App) saveQuizDraft(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findOpenModule(w, r, session)
	if module == nil {
		return
	}
	revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if err != nil || revision <= 0 || revision > 1<<53-1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	position := 0
	if value := r.PostForm.Get("position"); value != "" {
		position, err = strconv.Atoi(value)
		if err != nil || position < 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	studentID, moduleID := session.User.ID, module.ID
	err = a.store.Transaction(func(tx sqlite.Tx) error {
		variant, err := loadVariant(tx, studentID, moduleID)
		if err != nil {
			return err
		}
		if variant == nil || variant.Token != r.PostForm.Get("variant") {
			return errVariantExpired
		}
		rows, err := tx.Query("SELECT lecture_closed OR quiz_closed FROM module_access WHERE module_id = ?", moduleID)
		if err != nil {
			return err
		}
		if len(rows) > 0 && rows[0].Int(0) == 1 {
			return errModuleClosed
		}

		if position >= len(variant.Questions) {
			return errInvalidDraft
		}
		selected := make([]int, 0)
		for _, question := range variant.Questions {
			answers := r.PostForm["question_"+strconv.Itoa(question.ID)]
			if len(answers) == 0 {
				continue
			}
			if _, valid := question.Check(answers); !valid {
				return errInvalidDraft
			}
			for _, answer := range answers {
				id, _ := strconv.Atoi(answer)
				selected = append(selected, id)
			}
		}
		data, err := json.Marshal(selected)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO quiz_drafts (student_id, module_id, revision, answers, position)
			VALUES (?, ?, CAST(? AS INTEGER), ?, ?)
			ON CONFLICT(student_id, module_id) DO UPDATE
			SET revision = excluded.revision, answers = excluded.answers, position = excluded.position
			WHERE excluded.revision > quiz_drafts.revision`,
			studentID, moduleID, strconv.FormatInt(revision, 10), string(data), position)
		return err
	})
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errVariantExpired):
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, errModuleClosed):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, errInvalidDraft):
		w.WriteHeader(http.StatusBadRequest)
	default:
		a.fail(w, session, err)
	}
}

func (a *App) updateQuizSettings(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	value := strings.TrimSpace(r.PostForm.Get("question_limit"))
	limit := 0
	if value != "" {
		var err error
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 {
			a.sessions.addFlash(session, "warning", "Введите целое число от 1 или оставьте поле пустым, чтобы брать все вопросы.")
			redirect(w, r, teacherModuleURL(module.ID))
			return
		}
	}
	tooLarge := false
	err := a.store.Transaction(func(tx sqlite.Tx) error {
		if limit == 0 {
			_, err := tx.Exec("DELETE FROM quiz_settings WHERE module_id = ?", module.ID)
			return err
		}
		rows, err := tx.Query("SELECT count(*) FROM questions WHERE module_id = ?", module.ID)
		if err != nil {
			return err
		}
		if limit > rows[0].Int(0) {
			tooLarge = true
			return nil
		}
		_, err = tx.Exec(`INSERT INTO quiz_settings (module_id, question_limit) VALUES (?, ?)
			ON CONFLICT(module_id) DO UPDATE SET question_limit = excluded.question_limit`, module.ID, limit)
		return err
	})
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if tooLarge {
		a.sessions.addFlash(session, "warning", "В банке пока меньше вопросов. Добавьте вопросы или уменьшите размер варианта.")
	} else {
		a.sessions.addFlash(session, "success", "Размер варианта сохранён.")
	}
	redirect(w, r, teacherModuleURL(module.ID))
}
