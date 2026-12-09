package main

import (
	"fmt"

	"minilms/internal/sqlite"
)

const (
	demoTeacherName     = "teacher"
	demoTeacherPassword = "Teacher123!"
	demoStudentName     = "student"
	demoStudentPassword = "Student123!"
)

func (s Store) seed() error {
	return s.Transaction(func(tx sqlite.Tx) error {
		for _, user := range []struct{ name, password, role string }{
			{demoTeacherName, demoTeacherPassword, teacherRole},
			{demoStudentName, demoStudentPassword, studentRole},
		} {
			rows, err := tx.Query("SELECT role FROM users WHERE username = ?", user.name)
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				if rows[0].Text(0) != user.role {
					return fmt.Errorf("логин %s уже используется аккаунтом с другой ролью", user.name)
				}
				continue
			}
			hash, err := hashPassword(user.password)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)",
				user.name, hash, user.role); err != nil {
				return err
			}
		}
		return seedModules(tx)
	})
}

func (s Store) enrollDemoStudent() error {
	user, err := s.userByName(demoStudentName)
	if err != nil || user == nil || user.Role != studentRole {
		return err
	}
	enrolled, err := s.enrolled(user.ID)
	if err != nil || enrolled || !checkPassword(demoStudentPassword, user.Hash) {
		return err
	}
	_, err = s.Exec(`INSERT OR IGNORE INTO course_members (student_id, full_name, group_name)
		SELECT id, ?, ? FROM users WHERE id = ? AND password_hash = ?`,
		"Иванов Иван Иванович", "ИС-21", user.ID, user.Hash)
	return err
}

type demoQuestion struct {
	text    string
	options []string
	correct int
}

func seedModules(tx sqlite.Tx) error {
	modules := []struct {
		title, lecture string
		threshold      int
		questions      []demoQuestion
	}{
		{
			"Переменные и типы в Go",
			`Цель: научиться хранить значения, различать их типы и вычислять простые выражения.

1. Объявление переменной
Внутри функции запись quantity := 4 создаёт переменную quantity типа int. Запись var quantity int тоже объявляет переменную типа int, но без начального значения она получает ноль. Знак := объявляет, а = присваивает новое значение уже объявленной переменной.

2. Основные типы
int хранит целые числа, float64 — числа с дробной частью, string — текст, bool — true или false. Строка "42" и число 42 имеют разные типы. Go не складывает число и строку без явного преобразования.

3. Пример: стоимость заказа
    quantity := 4
    price := 125
    total := quantity * price
    fmt.Println(total) // 500

Деление целых отбрасывает дробную часть: 7 / 2 даёт 3. Для дробного результата используй float64(7) / 2.

Попробуй: посчитай стоимость пяти товаров по 120 рублей, затем прибавь доставку 90 рублей. Ответ: 690 рублей.`,
			80,
			[]demoQuestion{
				{"Какой тип Go выведет в записи quantity := 4?", []string{"int", "string", "float64", "bool"}, 1},
				{"Какое значение у var total int сразу после объявления?", []string{"1", "nil", "0", "Ошибка компиляции"}, 3},
				{"Как изменить уже объявленную quantity, не объявляя её заново?", []string{"quantity := 5", "quantity = 5", "var quantity = 5", "quantity == 5"}, 2},
				{"Каков результат целочисленного выражения 7 / 2?", []string{"4", "3.5", "2", "3"}, 4},
				{"Что напечатает пример со стоимостью заказа?", []string{"500", "129", "125", "4"}, 1},
			},
		},
		{
			"Условия и проверки",
			`Цель: выбирать действие в зависимости от входных данных.

1. Ветвление
Условие if должно быть логическим выражением. Если оно истинно, выполняется первый блок. Иначе Go проверяет else if или выполняет else. Фигурные скобки обязательны.

2. Сравнение и логические выражения
== проверяет равенство, != — различие, >= — «больше или равно». Оператор && требует истинности обоих условий, || — хотя бы одного, ! меняет true на false и наоборот.

3. Пример: результат теста
    score := 80
    if score < 0 || score > 100 {
        fmt.Println("Некорректный балл")
    } else if score >= 80 {
        fmt.Println("Зачёт")
    } else {
        fmt.Println("Повторить тему")
    }

Важно проверить корректность балла до проверки порога. Если поменять порядок, значение 120 могло бы ошибочно дать зачёт.

Попробуй: прогони пример для 79, 80 и 120. Получатся «Повторить тему», «Зачёт» и «Некорректный балл».`,
			80,
			[]demoQuestion{
				{"Что выведет пример при score == 80?", []string{"Повторить тему", "Зачёт", "Некорректный балл", "Ничего"}, 2},
				{"Какой оператор проверяет равенство?", []string{"=", ":=", "!=", "=="}, 4},
				{"Когда выражение a && b истинно?", []string{"Когда оба условия истинны", "Когда истинно хотя бы одно", "Когда оба ложны", "Всегда"}, 1},
				{"Какое условие обнаружит балл вне диапазона от 0 до 100?", []string{"score >= 0", "score < 0 && score > 100", "score < 0 || score > 100", "score == 100"}, 3},
				{"Что выведет пример при score == 120?", []string{"Зачёт", "Повторить тему", "true", "Некорректный балл"}, 4},
			},
		},
		{
			"Циклы и срезы",
			`Цель: обрабатывать набор значений, а не записывать одно и то же действие несколько раз.

1. Цикл for
В записи for i := 0; i < 3; i++ сначала выполняется инициализация i, затем перед каждым шагом проверяется условие, а после шага выполняется i++. Тело запустится для i равного 0, 1 и 2.

2. Срез
Срез scores := []int{72, 88, 95} содержит три числа. Индексация начинается с нуля: scores[0] — 72. Функция len(scores) возвращает длину. Запись scores = append(scores, 100) добавляет новый элемент, а возвращённый срез сохраняется обратно в scores.

3. Пример: сколько студентов получили зачёт
    scores := []int{72, 88, 95}
    passed := 0
    for _, score := range scores {
        if score >= 80 {
            passed++
        }
    }
    fmt.Println(passed) // 2

range даёт индекс и значение. Нижнее подчёркивание позволяет отбросить индекс, если он не нужен.

Попробуй: добавь в срез балл 80. Теперь зачёт получат три студента.`,
			80,
			[]demoQuestion{
				{"Какие значения принимает i в цикле for i := 0; i < 3; i++?", []string{"1, 2, 3", "0, 1, 2, 3", "0, 1, 2", "Только 3"}, 3},
				{"Чему равен scores[0] для []int{72, 88, 95}?", []string{"72", "88", "95", "0"}, 1},
				{"Что возвращает len([]int{72, 88, 95})?", []string{"2", "72", "95", "3"}, 4},
				{"Что получает score в for _, score := range scores?", []string{"Индекс элемента", "Значение элемента", "Длину среза", "Только первый элемент"}, 2},
				{"Что выведет пример после добавления балла 80?", []string{"1", "2", "3", "4"}, 3},
			},
		},
		{
			"Функции и карты",
			`Цель: вынести вычисление в функцию и хранить результаты по имени.

1. Функции
Функция получает параметры и может вернуть результат. В func passed(score int) bool параметр score имеет тип int, а возвращаемое значение — bool. return завершает функцию и передаёт результат вызывающему коду.

2. Карты
Карта map[string]int хранит целые значения по строковым ключам. Выражение scores["Иван"] получает значение по ключу. Для отсутствующего ключа оно вернёт ноль. Чтобы отличить отсутствующий ключ от записанного нуля, используй второе значение: score, ok := scores["Иван"].

3. Пример: проверка записи в журнале
    func passed(score int) bool {
        return score >= 80
    }

    // Внутри main:
    scores := map[string]int{"Иван": 82, "Анна": 77}
    score, ok := scores["Иван"]
    if ok && passed(score) {
        fmt.Println("Зачёт")
    }

Попробуй: замени «Иван» на «Анна», затем на отсутствующее имя. В обоих случаях строка «Зачёт» не появится, но ok будет истинным только для Анны.`,
			80,
			[]demoQuestion{
				{"Какой тип результата у функции func passed(score int) bool?", []string{"int", "string", "bool", "Функция ничего не возвращает"}, 3},
				{"Какой тип у ключей map[string]int?", []string{"int", "bool", "float64", "string"}, 4},
				{"Что означает ok == false в записи score, ok := scores[name]?", []string{"Баллы равны нулю", "Ключ отсутствует", "Студент получил зачёт", "Карта отсортирована"}, 2},
				{"Что вернёт passed(77) из примера?", []string{"false", "true", "77", "nil"}, 1},
				{"Почему для Ивана выводится «Зачёт»?", []string{"Иван первый в карте", "В карте два ключа", "Ключ есть и 82 не меньше 80", "Функция всегда возвращает true"}, 3},
			},
		},
	}
	// Seed a course only on an empty database to avoid appending demo modules to an existing course.
	rows, err := tx.Query("SELECT id FROM modules LIMIT 1")
	if err != nil || len(rows) > 0 {
		return err
	}
	for _, module := range modules {
		id, err := insertModule(tx, module.title, module.lecture, module.threshold)
		if err != nil {
			return err
		}
		for _, question := range module.questions {
			options := make([]Option, len(question.options))
			for i, text := range question.options {
				options[i] = Option{Text: text, Correct: i+1 == question.correct}
			}
			if err := saveQuestion(tx, id, question.text, options); err != nil {
				return err
			}
		}
	}
	return nil
}
