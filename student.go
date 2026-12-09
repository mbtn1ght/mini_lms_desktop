package main

import (
	"errors"
	"net/http"
	"strconv"
)

func (a *App) studentModules(w http.ResponseWriter, r *http.Request, session *Session) {
	rows, err := a.store.studentModuleRows(session.User.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	activeVariants, err := a.store.Query("SELECT module_id FROM quiz_variants WHERE student_id = ?", session.User.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	started := make(map[int]bool, len(activeVariants))
	for _, variant := range activeVariants {
		started[variant.Int(0)] = true
	}
	var startedModules []ModuleRow
	for _, row := range rows {
		if started[row.ID] && row.CanOpen() && (row.Result == nil || !row.Result.Perfect()) {
			startedModules = append(startedModules, row)
		}
	}
	filter := r.URL.Query().Get("status")
	switch filter {
	case "passed", "available":
	default:
		filter = "all"
	}
	a.render(w, session, "student_modules.html", Page{
		ModuleRows: rows, Profile: summarizeProfile(rows),
		FilteredModules: filterModules(rows, filter), StartedModules: startedModules, ModuleFilter: filter,
	}, http.StatusOK)
}

func (a *App) studentProfile(w http.ResponseWriter, r *http.Request, session *Session) {
	rows, err := a.store.studentModuleRows(session.User.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	name, group, err := a.store.studentProfileDetails(session.User.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "profile.html", Page{
		ModuleRows: rows, Profile: summarizeProfile(rows), FilteredModules: filterModules(rows, "passed"),
		FullName: name, GroupName: group,
	}, http.StatusOK)
}

func filterModules(rows []ModuleRow, filter string) []ModuleRow {
	if filter == "all" {
		return rows
	}
	var filtered []ModuleRow
	for _, row := range rows {
		if row.Status() == filter {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func summarizeProfile(rows []ModuleRow) Profile {
	var profile Profile
	for _, row := range rows {
		if row.Status() == "passed" {
			profile.Passed++
		}
	}
	if len(rows) > 0 {
		profile.Percent = profile.Passed * 100 / len(rows)
	}
	return profile
}

func (s Store) studentModuleRows(studentID int) ([]ModuleRow, error) {
	modules, err := s.modules(false)
	if err != nil {
		return nil, err
	}
	progress, err := s.Query(`SELECT module_id, best_percent, passed, attempts
		FROM progress WHERE student_id = ?`, studentID)
	if err != nil {
		return nil, err
	}
	progressByModule := make(map[int]*Progress, len(progress))
	for _, item := range progress {
		progressByModule[item.Int(0)] = rowProgress(item, 1)
	}
	rows := make([]ModuleRow, 0, len(modules))
	available := true
	var prerequisiteTitle string
	for _, module := range modules {
		result := progressByModule[module.ID]
		rows = append(rows, ModuleRow{
			Module: module, Available: available, PrerequisiteTitle: prerequisiteTitle, Result: result,
		})
		if available && (result == nil || !result.Passed) {
			available = false
			prerequisiteTitle = module.Title
		}
	}
	return rows, nil
}

func (a *App) findReviewModule(w http.ResponseWriter, r *http.Request, session *Session) (*Module, *Progress) {
	module := a.lookupModule(w, r, session)
	if module == nil {
		return nil, nil
	}
	progress, err := a.store.moduleProgress(session.User.ID, module.ID)
	if err != nil {
		a.fail(w, session, err)
		return nil, nil
	}
	if (progress == nil || !progress.Passed) && !a.checkPrerequisite(w, session, module.ID) {
		return nil, nil
	}
	return module, progress
}

func (a *App) findReadableLecture(w http.ResponseWriter, r *http.Request, session *Session) (*Module, *Progress) {
	module, progress := a.findReviewModule(w, r, session)
	if module != nil && module.Closed && (progress == nil || !progress.Passed) {
		a.showError(w, session, http.StatusForbidden, "Преподаватель временно закрыл модуль.")
		return nil, nil
	}
	return module, progress
}

func (a *App) lecture(w http.ResponseWriter, r *http.Request, session *Session) {
	if module, progress := a.findReadableLecture(w, r, session); module != nil {
		a.render(w, session, "lecture.html", Page{Module: module, Progress: progress}, http.StatusOK)
	}
}

func (a *App) quizHistory(w http.ResponseWriter, r *http.Request, session *Session) {
	module, progress := a.findReviewModule(w, r, session)
	if module == nil {
		return
	}
	attempts, legacy, err := a.store.attemptHistory(session.User.ID, module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	a.render(w, session, "quiz_history.html", Page{
		Module: module, Attempts: attempts, LegacyAttempts: legacy,
		CanReadLecture: !module.Closed || (progress != nil && progress.Passed),
	}, http.StatusOK)
}

func (a *App) lectureAccess(w http.ResponseWriter, r *http.Request, session *Session) {
	if module, _ := a.findReadableLecture(w, r, session); module != nil {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *App) studentAccess(w http.ResponseWriter, r *http.Request, session *Session) {
	if a.findOpenModule(w, r, session) != nil {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *App) quiz(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findOpenModule(w, r, session)
	if module == nil {
		return
	}
	progress, err := a.store.moduleProgress(session.User.ID, module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	lectureURL := "/modules/" + strconv.Itoa(module.ID)
	if progress != nil && progress.Perfect() {
		a.quizError(w, r, session, lectureURL, errPerfectScore)
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method == http.MethodGet {
		variant, err := a.store.startVariant(session.User.ID, module.ID)
		if err != nil {
			a.quizError(w, r, session, lectureURL, err)
			return
		}
		module.PassPercent = variant.Threshold
		a.render(w, session, "quiz.html", Page{Module: module, Questions: variant.Questions,
			AttemptNumber: variant.Number, VariantToken: variant.Token,
			DraftRevision: variant.DraftRevision, DraftPosition: variant.DraftPosition, DraftSelection: variant.DraftSelection}, http.StatusOK)
		return
	}
	variant, err := loadVariant(a.store.DB, session.User.ID, module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if variant == nil || r.PostForm.Get("variant") != variant.Token {
		a.quizError(w, r, session, lectureURL, errVariantExpired)
		return
	}

	correct := 0
	for _, question := range variant.Questions {
		answers := r.PostForm["question_"+strconv.Itoa(question.ID)]
		checked, valid := question.Check(answers)
		if !valid {
			a.sessions.addFlash(session, "warning", "Ответьте на каждый вопрос. Если тест изменился, выберите ответы заново.")
			redirect(w, r, lectureURL+"/quiz")
			return
		}
		if checked {
			correct++
		}
	}
	score := 100 * correct / len(variant.Questions)
	number, err := a.store.recordAttempt(session.User.ID, module.ID, score, variant.Threshold, variant.Token)
	if err != nil {
		a.quizError(w, r, session, lectureURL, err)
		return
	}
	result := "Результат " + strconv.Itoa(score) + "%."
	attemptLabel := " Попытка №" + strconv.Itoa(number) + "."
	if score >= variant.Threshold {
		a.sessions.addFlash(session, "success", result+" Модуль пройден!"+attemptLabel)
		redirect(w, r, "/modules")
	} else {
		a.sessions.addFlash(session, "danger", result+" Для сдачи нужно "+strconv.Itoa(variant.Threshold)+"%."+attemptLabel)
		redirect(w, r, lectureURL)
	}
}

func (a *App) quizError(w http.ResponseWriter, r *http.Request, session *Session, lectureURL string, err error) {
	switch {
	case errors.Is(err, errEmptyBank):
		a.sessions.addFlash(session, "warning", "Преподаватель ещё не добавил вопросы.")
	case errors.Is(err, errPerfectScore):
		a.sessions.addFlash(session, "info", "Уже набрано 100%. Тест завершён.")
	case errors.Is(err, errVariantExpired):
		a.sessions.addFlash(session, "warning", "Этот вариант уже завершён или устарел. Откройте тест заново.")
	case errors.Is(err, errModuleClosed):
		a.showError(w, session, http.StatusForbidden, "Преподаватель временно закрыл модуль.")
		return
	default:
		a.fail(w, session, err)
		return
	}
	redirect(w, r, lectureURL)
}
