(() => {
    const editor = document.querySelector("[data-question-editor]");
    if (!editor) return;
    const list = editor.querySelector("[data-options]");
    const add = editor.querySelector("[data-add-option]");
    const limit = Number(editor.dataset.limit);
    const rowTemplate = list.firstElementChild.cloneNode(true);

    function sync() {
        const rows = [...list.children];
        rows.forEach((row, index) => {
            const number = index + 1;
            const id = "answer_" + number;
            const label = row.querySelector("[data-option-label]");
            row.setAttribute("aria-label", "Вариант " + number);
            label.textContent = "Вариант " + number;
            label.htmlFor = id;
            row.querySelector('[name="option"]').id = id;
            row.querySelector('[name="correct"]').value = String(number);
            row.querySelector("[data-remove-option]").disabled = rows.length <= 2;
        });
        add.disabled = rows.length >= limit;
    }

    add.addEventListener("click", () => {
        if (list.children.length >= limit) return;
        const row = rowTemplate.cloneNode(true);
        const input = row.querySelector('[name="option"]');
        input.value = "";
        row.querySelector('[name="correct"]').checked = false;
        list.append(row);
        sync();
        input.focus();
    });

    list.addEventListener("click", event => {
        const remove = event.target.closest("[data-remove-option]");
        if (!remove || list.children.length <= 2) return;
        const row = remove.closest("[data-option-row]");
        const neighbor = row.nextElementSibling || row.previousElementSibling;
        row.remove();
        sync();
        neighbor.querySelector('[name="option"]').focus();
    });
    sync();
})();
