(() => {
    const form = document.querySelector("form[data-draft-url]");
    if (!form) return;
    const status = form.querySelector("[data-draft-status]");
    const questions = [...form.querySelectorAll("[data-quiz-question]")];
    const numbers = [...form.querySelectorAll("[data-question-index]")];
    const viewOptions = [...form.querySelectorAll("[data-quiz-view]")];
    const toolbar = form.querySelector("[data-quiz-toolbar]");
    const counter = form.querySelector("[data-quiz-counter]");
    const navigation = form.querySelector("[data-quiz-nav]");
    const answeredCount = form.querySelector("[data-quiz-answered]");
    const review = form.querySelector("[data-quiz-review]");
    const reviewText = form.querySelector("[data-quiz-review-text]");
    const missingButton = form.querySelector("[data-quiz-missing]");
    const previous = form.querySelector("[data-quiz-previous]");
    const next = form.querySelector("[data-quiz-next]");
    const submit = form.querySelector("[data-quiz-submit]");
    let current = Math.max(0, Math.min(Number(form.dataset.draftPosition) || 0, questions.length - 1));
    let reviewing = false;
    let showAll = false;
    let firstMissing = -1;
    let revision = Number(form.dataset.draftRevision);
    let needsRetry = false;

    const saveDraft = async () => {
        const requestRevision = Math.max(revision + 1, Date.now());
        revision = requestRevision;
        needsRetry = false;
        const body = new URLSearchParams(new FormData(form));
        body.set("revision", String(requestRevision));
        body.set("position", String(current));
        status.textContent = "Сохраняем черновик…";

        let saved = false;
        try {
            const response = await fetch(form.dataset.draftUrl, {
                method: "POST",
                body,
                redirect: "manual",
                keepalive: body.toString().length < 60_000,
            });
            saved = response.status === 204;
        } catch {
            // The current choices remain on the form even if a save fails.
        }
        if (revision !== requestRevision) return;
        needsRetry = !saved;
        status.textContent = saved ? "Черновик сохранён." : "Черновик пока не сохранён.";
    };

    const updateProgress = () => {
        const answered = questions.map(question => Boolean(question.querySelector("input:checked")));
        firstMissing = answered.indexOf(false);
        const count = answered.filter(Boolean).length;
        answeredCount.textContent = "Отвечено: " + count + " из " + questions.length;
        numbers.forEach((button, index) => {
            button.classList.toggle("quiz-answered", answered[index]);
            if (!reviewing && index === current) {
                button.setAttribute("aria-current", "step");
            } else {
                button.removeAttribute("aria-current");
            }
            button.setAttribute("aria-label", "Вопрос " + (index + 1) + (answered[index] ? ", ответ выбран" : ", без ответа"));
        });
        reviewText.textContent = firstMissing === -1
            ? "Ответы выбраны во всех вопросах."
            : "Вопросов без ответа: " + (questions.length - count) + ".";
        missingButton.hidden = firstMissing === -1;
        submit.disabled = firstMissing !== -1;
    };

    const render = (focus = false) => {
        toolbar.hidden = false;
        questions.forEach((question, index) => {
            question.hidden = reviewing || (!showAll && index !== current);
        });
        counter.textContent = reviewing ? "Проверка ответов" : showAll
            ? "Все вопросы"
            : "Вопрос " + (current + 1) + " из " + questions.length;
        previous.hidden = !reviewing && (showAll || current === 0);
        previous.textContent = reviewing ? "К вопросам" : "Назад";
        next.hidden = reviewing;
        next.textContent = showAll || current === questions.length - 1 ? "Проверить ответы" : "Далее";
        viewOptions.forEach(button => {
            button.setAttribute("aria-pressed", String((button.dataset.quizView === "all") === showAll));
        });
        review.hidden = !reviewing;
        submit.hidden = !reviewing;
        updateProgress();
        if (focus) counter.focus();
    };

    const openQuestion = index => {
        const changed = current !== index;
        reviewing = false;
        current = index;
        navigation.open = false;
        render(!showAll);
        if (showAll) questions[current].focus();
        if (changed) saveDraft();
    };

    // Keep hidden answers in the form for both autosave and final submission.
    form.querySelectorAll("[data-quiz-question] input[required]").forEach(input => {
        input.required = false;
    });
    viewOptions.forEach(button => button.addEventListener("click", () => {
        showAll = button.dataset.quizView === "all";
        reviewing = false;
        navigation.open = false;
        render();
    }));
    numbers.forEach((button, index) => button.addEventListener("click", () => openQuestion(index)));
    previous.addEventListener("click", () => openQuestion(reviewing ? current : current - 1));
    next.addEventListener("click", () => {
        if (!showAll && current < questions.length - 1) {
            openQuestion(current + 1);
        } else {
            navigation.open = false;
            reviewing = true;
            render(true);
        }
    });
    missingButton.addEventListener("click", () => openQuestion(firstMissing));
    form.addEventListener("submit", event => {
        if (!reviewing || firstMissing !== -1) event.preventDefault();
    });
    form.addEventListener("change", event => {
        if (!event.target.matches('input[name^="question_"]')) return;
        if (showAll) current = questions.indexOf(event.target.closest("[data-quiz-question]"));
        updateProgress();
        saveDraft();
    });
    render();

    window.addEventListener("online", () => {
        if (needsRetry) saveDraft();
    });
    window.addEventListener("pagehide", () => {
        if (needsRetry) saveDraft();
    });
})();
