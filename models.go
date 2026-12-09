package main

import (
	"errors"
	"strconv"
	"time"

	"minilms/internal/sqlite"
)

const (
	studentRole = "student"
	teacherRole = "teacher"
)

type User struct {
	ID                   int
	Username, Role, Hash string
}

type Module struct {
	VariantSize                    int
	Closed                         bool
	Draft                          bool
	ID, PassPercent, QuestionCount int
	Title, Lecture, Filename, MIME string
}

type Question struct {
	ID      int
	Text    string
	Options []Option
}

type Option struct {
	ID      int
	Text    string
	Correct bool
}

func (q Question) Multiple() bool {
	count := 0
	for _, option := range q.Options {
		if option.Correct {
			count++
		}
	}
	return count > 1
}

func (q Question) Check(answers []string) (correct, valid bool) {
	if len(answers) == 0 || (len(answers) > 1 && !q.Multiple()) {
		return false, false
	}
	selected := make(map[int]bool, len(answers))
	for _, value := range answers {
		id, err := strconv.Atoi(value)
		if err != nil || selected[id] {
			return false, false
		}
		selected[id] = true
	}
	validCount := 0
	correct = true
	for _, option := range q.Options {
		chosen := selected[option.ID]
		if chosen {
			validCount++
		}
		correct = correct && chosen == option.Correct
	}
	return correct, validCount == len(selected)
}

type Progress struct {
	Best, Attempts int
	Passed         bool
}

func (p Progress) Perfect() bool { return p.Best == 100 }

type Document struct {
	Filename, MIME string
	Content        []byte
}

type Store struct{ *sqlite.DB }

func (s Store) init() error {
	// Table and column names match the previous Flask version.
	tables := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL, role TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS modules (
			id INTEGER PRIMARY KEY, title TEXT NOT NULL, lecture TEXT NOT NULL,
			pass_percent INTEGER NOT NULL CHECK (pass_percent BETWEEN 1 AND 100))`,
		`CREATE TABLE IF NOT EXISTS questions (
			id INTEGER PRIMARY KEY, module_id INTEGER NOT NULL REFERENCES modules(id),
			text TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ix_questions_module_id ON questions(module_id)`,
		`CREATE TABLE IF NOT EXISTS options (
			id INTEGER PRIMARY KEY, question_id INTEGER NOT NULL REFERENCES questions(id),
			text TEXT NOT NULL, is_correct INTEGER NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS ix_options_question_id ON options(question_id)`,
		`CREATE TABLE IF NOT EXISTS progress (
			student_id INTEGER NOT NULL REFERENCES users(id),
			module_id INTEGER NOT NULL REFERENCES modules(id),
			best_percent INTEGER NOT NULL, passed INTEGER NOT NULL, attempts INTEGER NOT NULL,
			PRIMARY KEY (student_id, module_id))`,
		`CREATE TABLE IF NOT EXISTS lecture_files (
			module_id INTEGER PRIMARY KEY REFERENCES modules(id),
			filename TEXT NOT NULL, mime_type TEXT NOT NULL, content BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS quiz_attempts (
			student_id INTEGER NOT NULL REFERENCES users(id),
			module_id INTEGER NOT NULL REFERENCES modules(id),
			number INTEGER NOT NULL, score INTEGER NOT NULL,
			threshold INTEGER NOT NULL, submitted_at INTEGER NOT NULL,
			PRIMARY KEY (student_id, module_id, number))`,
		`CREATE TABLE IF NOT EXISTS module_drafts (
			module_id INTEGER PRIMARY KEY REFERENCES modules(id))`,
		`CREATE TABLE IF NOT EXISTS module_access (
			module_id INTEGER PRIMARY KEY REFERENCES modules(id),
			lecture_closed INTEGER NOT NULL CHECK(lecture_closed IN (0, 1)),
			quiz_closed INTEGER NOT NULL CHECK(quiz_closed IN (0, 1)))`,
		`CREATE TABLE IF NOT EXISTS deleted_modules (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS course_settings (
			id INTEGER PRIMARY KEY CHECK(id = 1), password_hash TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS course_members (
			student_id INTEGER PRIMARY KEY REFERENCES users(id),
			full_name TEXT NOT NULL, group_name TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS quiz_settings (
			module_id INTEGER PRIMARY KEY REFERENCES modules(id),
			question_limit INTEGER NOT NULL CHECK(question_limit > 0))`,
		`CREATE TABLE IF NOT EXISTS quiz_variants (
			student_id INTEGER NOT NULL REFERENCES users(id),
			module_id INTEGER NOT NULL REFERENCES modules(id),
			token TEXT NOT NULL, questions TEXT NOT NULL, threshold INTEGER NOT NULL,
			PRIMARY KEY (student_id, module_id))`,
		`CREATE TABLE IF NOT EXISTS quiz_drafts (
			student_id INTEGER NOT NULL, module_id INTEGER NOT NULL,
			revision INTEGER NOT NULL, answers TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (student_id, module_id),
			FOREIGN KEY (student_id, module_id) REFERENCES quiz_variants(student_id, module_id)
				ON DELETE CASCADE)`,
	}
	return s.Transaction(func(tx sqlite.Tx) error {
		for _, sql := range tables {
			if _, err := tx.Exec(sql); err != nil {
				return err
			}
		}
		columns, err := tx.Query("PRAGMA table_info(quiz_drafts)")
		if err != nil {
			return err
		}
		for _, column := range columns {
			if column.Text(1) == "position" {
				return nil
			}
		}
		_, err = tx.Exec("ALTER TABLE quiz_drafts ADD COLUMN position INTEGER NOT NULL DEFAULT 0")
		return err
	})
}

func (s Store) userByName(username string) (*User, error) {
	rows, err := s.Query("SELECT id, username, role, password_hash FROM users WHERE username = ?", username)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	return &User{ID: r.Int(0), Username: r.Text(1), Role: r.Text(2), Hash: r.Text(3)}, nil
}

const moduleFields = `SELECT m.id, m.pass_percent, m.title, m.lecture,
	COALESCE(f.filename, ''), COALESCE(f.mime_type, ''),
	(SELECT count(*) FROM questions q WHERE q.module_id = m.id), d.module_id IS NOT NULL,
	COALESCE(a.lecture_closed OR a.quiz_closed, 0), COALESCE(v.question_limit, 0)
	FROM modules m LEFT JOIN lecture_files f ON f.module_id = m.id
	LEFT JOIN module_drafts d ON d.module_id = m.id
	LEFT JOIN module_access a ON a.module_id = m.id
	LEFT JOIN quiz_settings v ON v.module_id = m.id`

func moduleFromRow(r sqlite.Row) Module {
	return Module{ID: r.Int(0), PassPercent: r.Int(1), Title: r.Text(2),
		Lecture: r.Text(3), Filename: r.Text(4), MIME: r.Text(5), QuestionCount: r.Int(6), Draft: r.Int(7) == 1,
		Closed: r.Int(8) == 1, VariantSize: r.Int(9)}
}

func (s Store) modules(includeDrafts bool) ([]Module, error) {
	sql := moduleFields
	if !includeDrafts {
		sql += " WHERE d.module_id IS NULL"
	}
	rows, err := s.Query(sql + " ORDER BY m.id")
	results := make([]Module, 0, len(rows))
	for _, r := range rows {
		results = append(results, moduleFromRow(r))
	}
	return results, err
}

func (s Store) module(id int) (*Module, error) {
	rows, err := s.Query(moduleFields+" WHERE m.id = ?", id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	module := moduleFromRow(rows[0])
	return &module, nil
}

func (s Store) canRead(studentID, moduleID int) (bool, error) {
	rows, err := s.Query(`SELECT COALESCE(p.passed, 0)
		FROM modules m LEFT JOIN progress p ON p.module_id = m.id AND p.student_id = ?
		WHERE m.id < ? AND NOT EXISTS (SELECT 1 FROM module_drafts d WHERE d.module_id = m.id)
		ORDER BY m.id DESC LIMIT 1`, studentID, moduleID)
	if err != nil {
		return false, err
	}
	return len(rows) == 0 || rows[0].Int(0) == 1, nil
}

func (s Store) questions(moduleID int) ([]Question, error) {
	return moduleQuestions(s.DB, moduleID)
}

type sqlReader interface {
	Query(string, ...any) ([]sqlite.Row, error)
}

func moduleQuestions(reader sqlReader, moduleID int) ([]Question, error) {
	rows, err := reader.Query(`SELECT q.id, q.text, o.id, o.text, o.is_correct
		FROM questions q JOIN options o ON o.question_id = q.id
		WHERE q.module_id = ? ORDER BY q.id, o.id`, moduleID)
	var questions []Question
	for _, r := range rows {
		id := r.Int(0)
		if len(questions) == 0 || questions[len(questions)-1].ID != id {
			questions = append(questions, Question{ID: id, Text: r.Text(1)})
		}
		last := &questions[len(questions)-1]
		last.Options = append(last.Options, Option{ID: r.Int(2), Text: r.Text(3), Correct: r.Int(4) == 1})
	}
	return questions, err
}

func (s Store) document(moduleID int) (*Document, error) {
	rows, err := s.Query("SELECT filename, mime_type, content FROM lecture_files WHERE module_id = ?", moduleID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	return &Document{Filename: r.Text(0), MIME: r.Text(1), Content: r.Blob(2)}, nil
}

type sqlWriter interface {
	Exec(string, ...any) (int, error)
}

func saveDocument(writer sqlWriter, moduleID int, doc *Document) error {
	_, err := writer.Exec(`INSERT INTO lecture_files (module_id, filename, mime_type, content)
		VALUES (?, ?, ?, ?) ON CONFLICT(module_id) DO UPDATE SET
		filename = excluded.filename, mime_type = excluded.mime_type, content = excluded.content`,
		moduleID, doc.Filename, doc.MIME, doc.Content)
	return err
}

func (s Store) createModule(title, lecture string, threshold int, doc *Document) (int, error) {
	var id int
	err := s.Transaction(func(tx sqlite.Tx) error {
		var err error
		id, err = insertModule(tx, title, lecture, threshold)
		if err == nil {
			_, err = tx.Exec("INSERT INTO module_drafts (module_id) VALUES (?)", id)
		}
		if err == nil && doc != nil {
			err = saveDocument(tx, id, doc)
		}
		return err
	})
	return id, err
}

func insertModule(tx sqlite.Tx, title, lecture string, threshold int) (int, error) {
	// A stale link must never point to a different module after deletion.
	return tx.Exec(`INSERT INTO modules (id, title, lecture, pass_percent)
		SELECT COALESCE(MAX(id), 0) + 1, ?, ?, ?
		FROM (SELECT id FROM modules UNION ALL SELECT id FROM deleted_modules)`, title, lecture, threshold)
}

func (s Store) removeModule(id int) error {
	return s.Transaction(func(tx sqlite.Tx) error {
		statements := []string{
			"INSERT OR IGNORE INTO deleted_modules (id) VALUES (?)",
			"DELETE FROM quiz_variants WHERE module_id = ?",
			"DELETE FROM quiz_settings WHERE module_id = ?",
			"DELETE FROM quiz_attempts WHERE module_id = ?",
			"DELETE FROM progress WHERE module_id = ?",
			"DELETE FROM options WHERE question_id IN (SELECT id FROM questions WHERE module_id = ?)",
			"DELETE FROM questions WHERE module_id = ?",
			"DELETE FROM lecture_files WHERE module_id = ?",
			"DELETE FROM module_access WHERE module_id = ?",
			"DELETE FROM module_drafts WHERE module_id = ?",
			"DELETE FROM modules WHERE id = ?",
		}
		for _, statement := range statements {
			if _, err := tx.Exec(statement, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func saveQuestion(writer sqlWriter, moduleID int, text string, options []Option) error {
	id, err := writer.Exec("INSERT INTO questions (module_id, text) VALUES (?, ?)", moduleID, text)
	if err != nil {
		return err
	}
	return insertOptions(writer, id, options)
}

func insertOptions(writer sqlWriter, id int, options []Option) error {
	for _, option := range options {
		isCorrect := 0
		if option.Correct {
			isCorrect = 1
		}
		if _, err := writer.Exec("INSERT INTO options (question_id, text, is_correct) VALUES (?, ?, ?)", id, option.Text, isCorrect); err != nil {
			return err
		}
	}
	return nil
}

type QuizAttempt struct {
	Number, Score, Threshold int
	Submitted                time.Time
}

func (a QuizAttempt) Passed() bool      { return a.Score >= a.Threshold }
func (a QuizAttempt) LocalDate() string { return a.Submitted.Local().Format("02.01.2006 15:04:05") }
func (a QuizAttempt) Timestamp() string { return a.Submitted.UTC().Format(time.RFC3339) }

func (s Store) moduleProgress(studentID, moduleID int) (*Progress, error) {
	rows, err := s.Query("SELECT best_percent, passed, attempts FROM progress WHERE student_id = ? AND module_id = ?", studentID, moduleID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rowProgress(rows[0], 0), nil
}

func (s Store) attemptHistory(studentID, moduleID int) ([]QuizAttempt, int, error) {
	rows, err := s.Query(`SELECT p.attempts, COALESCE(a.number, 0), COALESCE(a.score, 0),
		COALESCE(a.threshold, 0), COALESCE(a.submitted_at, 0)
		FROM progress p LEFT JOIN quiz_attempts a ON a.student_id = p.student_id AND a.module_id = p.module_id
		WHERE p.student_id = ? AND p.module_id = ? ORDER BY a.number DESC`, studentID, moduleID)
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	var attempts []QuizAttempt
	for _, row := range rows {
		if number := row.Int(1); number != 0 {
			attempts = append(attempts, QuizAttempt{
				Number: number, Score: row.Int(2), Threshold: row.Int(3),
				Submitted: time.Unix(int64(row.Int(4)), 0),
			})
		}
	}
	return attempts, rows[0].Int(0) - len(attempts), nil
}

var errPerfectScore = errors.New("test already has a perfect score")
var errModuleClosed = errors.New("module closed by teacher")
var errVariantExpired = errors.New("quiz variant already submitted or missing")

func (s Store) recordAttempt(studentID, moduleID, score, threshold int, token string) (int, error) {
	passed := 0
	if score >= threshold {
		passed = 1
	}
	number := 0
	err := s.Transaction(func(tx sqlite.Tx) error {
		closed, err := tx.Query("SELECT lecture_closed OR quiz_closed FROM module_access WHERE module_id = ?", moduleID)
		if err != nil {
			return err
		}
		if len(closed) > 0 && closed[0].Int(0) == 1 {
			return errModuleClosed
		}
		variant, err := tx.Query("SELECT token FROM quiz_variants WHERE student_id = ? AND module_id = ?", studentID, moduleID)
		if err != nil {
			return err
		}
		if len(variant) == 0 || variant[0].Text(0) != token {
			return errVariantExpired
		}
		rows, err := tx.Query("SELECT best_percent, attempts FROM progress WHERE student_id = ? AND module_id = ?", studentID, moduleID)
		if err != nil {
			return err
		}
		number = 1
		if len(rows) > 0 {
			if rows[0].Int(0) == 100 {
				return errPerfectScore
			}
			number = rows[0].Int(1) + 1
		}
		_, err = tx.Exec(`INSERT INTO progress (student_id, module_id, best_percent, passed, attempts)
			VALUES (?, ?, ?, ?, 1) ON CONFLICT(student_id, module_id) DO UPDATE SET
			best_percent = MAX(progress.best_percent, excluded.best_percent),
			passed = MAX(progress.passed, excluded.passed), attempts = progress.attempts + 1`,
			studentID, moduleID, score, passed)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO quiz_attempts (student_id, module_id, number, score, threshold, submitted_at)
			VALUES (?, ?, ?, ?, ?, ?)`, studentID, moduleID, number, score, threshold, int(time.Now().Unix()))
		if err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM quiz_variants WHERE student_id = ? AND module_id = ?", studentID, moduleID)
		return err
	})
	return number, err
}

func rowProgress(r sqlite.Row, offset int) *Progress {
	return &Progress{Best: r.Int(offset), Passed: r.Int(offset+1) == 1, Attempts: r.Int(offset + 2)}
}
