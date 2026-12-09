(() => {
    const key = "mini_lms_theme";
    const paletteKey = "mini_lms_palette";
    const palettes = ["classic", "ocean", "forest", "berry"];
    const readPreference = name => document.cookie.split("; ").find(value => value.startsWith(name + "="))?.split("=")[1];
    const writePreference = (name, value) => {
        document.cookie = name + "=" + value + "; Path=/; Max-Age=31536000; SameSite=Lax";
    };
    const root = document.documentElement;
    const applyPreferences = () => {
        root.dataset.bsTheme = readPreference(key) === "dark" ? "dark" : "light";
        const palette = readPreference(paletteKey);
        root.dataset.palette = palettes.includes(palette) ? palette : "classic";
    };
    applyPreferences();

    document.addEventListener("DOMContentLoaded", () => {
        const themeOptions = [...document.querySelectorAll('input[name="theme"]')];
        const paletteOptions = [...document.querySelectorAll("[data-palette-option]")];
        const syncOptions = () => {
            themeOptions.forEach(option => { option.checked = option.value === root.dataset.bsTheme; });
            paletteOptions.forEach(button => {
                button.setAttribute("aria-pressed", String(button.dataset.paletteOption === root.dataset.palette));
            });
        };
        themeOptions.forEach(option => option.addEventListener("change", () => {
            if (!option.checked) return;
            writePreference(key, option.value);
            root.dataset.bsTheme = option.value;
        }));
        paletteOptions.forEach(button => button.addEventListener("click", () => {
            const palette = button.dataset.paletteOption;
            writePreference(paletteKey, palette);
            root.dataset.palette = palette;
            syncOptions();
        }));
        syncOptions();
        window.addEventListener("pageshow", () => {
            applyPreferences();
            syncOptions();
        });
        const path = window.location.pathname;
        const active = [...document.querySelectorAll("[data-route]")]
            .filter(link => path === link.dataset.route || path.startsWith(link.dataset.route + "/"))
            .sort((left, right) => right.dataset.route.length - left.dataset.route.length)[0];
        active?.setAttribute("aria-current", "page");

        for (const toggle of document.querySelectorAll(".password-toggle")) {
            const password = document.getElementById(toggle.getAttribute("aria-controls"));
            if (!password) continue;
            const setVisibility = visible => {
                password.type = visible ? "text" : "password";
                toggle.classList.toggle("is-visible", visible);
                const label = visible ? "Скрыть пароль" : "Показать пароль";
                toggle.setAttribute("aria-label", label);
                toggle.title = label;
            };
            toggle.hidden = false;
            toggle.addEventListener("click", () => setVisibility(password.type === "password"));
            window.addEventListener("pageshow", () => setVisibility(false));
        }

        const access = document.querySelector("[data-access-url]");
        if (access) {
            let checking = false;
            const checkAccess = async () => {
                if (document.hidden || checking) return;
                checking = true;
                try {
                    const response = await fetch(access.dataset.accessUrl, {cache: "no-store", redirect: "manual"});
                    if ([401, 403, 404].includes(response.status) || response.type === "opaqueredirect") {
                        location.replace(location.href);
                    }
                } catch {
                    // The server still checks access on every page load and test submission.
                } finally {
                    checking = false;
                }
            };
            window.addEventListener("pageshow", checkAccess);
            window.addEventListener("focus", checkAccess);
            document.addEventListener("visibilitychange", checkAccess);
            window.setInterval(checkAccess, 3000);
        }
    });
})();
