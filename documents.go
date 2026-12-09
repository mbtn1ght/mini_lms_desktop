package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxFileSize = 10 << 20
	pdfMIME     = "application/pdf"
	docxMIME    = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

func readDocument(r *http.Request) (*Document, error) {
	if r.MultipartForm == nil {
		return nil, nil
	}
	files := r.MultipartForm.File["lecture_file"]
	if len(files) == 0 {
		return nil, nil
	}
	if len(files) != 1 {
		return nil, errors.New("Выберите один файл лекции.")
	}
	header := files[0]
	filename := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if !withinLength(filename, 1, 255) || !utf8.ValidString(filename) ||
		strings.ContainsFunc(filename, unicode.IsControl) {
		return nil, errors.New("Укажите более короткое имя файла без управляющих символов.")
	}

	var media string
	switch strings.ToLower(path.Ext(filename)) {
	case ".pdf":
		media = pdfMIME
	case ".docx":
		media = docxMIME
	default:
		return nil, errors.New("Выберите лекцию в формате PDF или Word (.docx).")
	}
	if header.Size > maxFileSize {
		return nil, errors.New("Файл лекции должен занимать не больше 10 МБ.")
	}
	file, err := header.Open()
	if err != nil {
		return nil, errors.New("Не удалось прочитать файл лекции.")
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return nil, errors.New("Не удалось прочитать файл лекции.")
	}
	if len(content) > maxFileSize {
		return nil, errors.New("Файл лекции должен занимать не больше 10 МБ.")
	}
	if media == pdfMIME && !bytes.HasPrefix(content, []byte("%PDF-")) {
		return nil, errors.New("Выбранный файл не похож на PDF.")
	}
	if media == docxMIME && !looksLikeWord(content) {
		return nil, errors.New("Выбранный файл не похож на документ Word (.docx).")
	}
	return &Document{Filename: filename, MIME: media, Content: content}, nil
}

func looksLikeWord(content []byte) bool {
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return false
	}
	hasTypes, hasDocument := false, false
	for _, file := range archive.File {
		switch file.Name {
		case "[Content_Types].xml":
			hasTypes = !file.FileInfo().IsDir()
		case "word/document.xml":
			hasDocument = !file.FileInfo().IsDir()
		}
	}
	return hasTypes && hasDocument
}

func (a *App) uploadDocument(w http.ResponseWriter, r *http.Request, session *Session) {
	module := a.findModule(w, r, session)
	if module == nil {
		return
	}
	document, err := readDocument(r)
	switch {
	case err != nil:
		a.sessions.addFlash(session, "danger", err.Error())
	case document == nil:
		a.sessions.addFlash(session, "danger", "Выберите файл лекции.")
	default:
		if err := saveDocument(a.store, module.ID, document); err != nil {
			a.fail(w, session, err)
			return
		}
		a.sessions.addFlash(session, "success", "Файл лекции сохранён.")
	}
	redirect(w, r, teacherModuleURL(module.ID))
}

func (a *App) lectureDocument(w http.ResponseWriter, r *http.Request, session *Session) {
	module, _ := a.findReadableLecture(w, r, session)
	if module == nil {
		return
	}
	document, err := a.store.document(module.ID)
	if err != nil {
		a.fail(w, session, err)
		return
	}
	if document == nil {
		a.showError(w, session, http.StatusNotFound, "Файл лекции не найден.")
		return
	}
	disposition := "attachment"
	if document.MIME == pdfMIME {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", document.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": document.Filename}))
	http.ServeContent(w, r, document.Filename, time.Time{}, bytes.NewReader(document.Content))
}

func (a *App) lecturePreview(w http.ResponseWriter, r *http.Request, session *Session) {
	module, _ := a.findReadableLecture(w, r, session)
	if module == nil {
		return
	}
	if module.MIME != pdfMIME {
		a.showError(w, session, http.StatusNotFound, "PDF-лекция не найдена.")
		return
	}
	a.render(w, session, "lecture_preview.html", Page{Module: module}, http.StatusOK)
}
