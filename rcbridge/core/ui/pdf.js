// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Showing PDF files, changing the order of their pages, and signing them, see
// pdfedit.go. The original is never changed before saving.

const isPDF = item => !item.dir && extension(item.name) === "pdf";
const canShowPDF = item => home.device.pdf && !item.missing && isPDF(item);

// Combine documents and images.
function mergeEntry(items) {
    const possible = home.device.pdf && items.length > 1 && items.every(item => !item.missing && (isPDF(item) || isImage(item)));
    return possible && ["Réunir en un PDF", "file", () => {
        const ids = shown.filter(item => selection.has(item.id)).map(item => item.id);
        clearSelection();
        showPDF(ids, "Document réuni.pdf");
    }];
}

// Show a file that was created and tell the user about it.
function showSaved({ id, name, dir }, more = "") {
    toast("« " + (name ?? nameOf(id)) + " » est enregistré." + more, more ? 7000 : undefined);
    if (dir === currentDir()) {
        load();
    } else {
        go(home.common.files === dir ? { page: "common" } : { page: "dir", id: dir });
    }
}

const showPDF = (ids, name, query) => new PDFScreen(ids, name, query).open();

// Ask for the password of a document. Returns nothing if the user gives up.
async function askPDFPassword(name, isWrong) {
    const dialog = new Dialog();
    const password = field("Mot de passe", { type: "password" });
    dialog.show("PDF protégé", [
        el("p", {}, "« " + name + " » a son propre mot de passe."),
        password.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Ouvrir", () => password.input.value ? dialog.close(password.input.value) : dialog.fail("Écrivez le mot de passe.")),
    ]);
    if (isWrong) {
        dialog.fail("Ce mot de passe n'est pas le bon.");
    }
    return dialog.done;
}

class PDFScreen extends Screen {
    // If there is a query, start with what was found.
    constructor(ids, name, query = "") {
        super(".pdf");
        this.query = query;
        this.ids = ids;
        this.name = name;
        this.files = [];
        this.pages = [];
        this.history = [];
        this.selected = new Set();
        // Pages are only drawn near the visible part.
        this.observer = new IntersectionObserver(entries => entries.forEach(({ target, isIntersecting }) =>
            isIntersecting ? target.load() : target.unload()), { rootMargin: "120% 0px" });
        this.dialog.onclose = () => {
            this.closed = true;
            this.observer.disconnect();
            this.doc && call("pdf.close", { id: this.doc }).catch(() => {});
        };
    }

    get isSingle() {
        return this.ids.length === 1;
    }

    async open() {
        const close = () => this.dialog.close();
        const openWith = this.isSingle && iconButton("Ouvrir avec…", "open", () => {
            close();
            openItem({ id: this.ids[0], name: this.name }, { choose: onPhone() });
        });
        this.openWith = openWith;
        this.fill(this.name, close, openWith, el("div.empty", {}, el("div.waiting", {}, el("span.spinner"), "Ouverture…")));
        try {
            const result = await call("pdf.open", { ids: this.ids });
            this.doc = result.doc;
            if (this.closed) {
                await call("pdf.close", { id: this.doc });
                return;
            }
            const files = await this.unlock(result);
            if (!files) {
                return close();
            }
            this.pages = this.addFiles(files);
        } catch (error) {
            this.closed || this.fill(this.name, close, openWith, el("div.empty", {}, error.message));
            return;
        }
        this.isSingle ? this.showPages() : this.showGrid();
        if (this.isSingle && this.query) {
            this.showSearch();
        }
    }

    // Ask for passwords until all files can be read.
    async unlock(result) {
        while (result?.locked) {
            const password = await askPDFPassword(result.locked, result.wrong);
            if (!password || this.closed) {
                return null;
            }
            result = await call("pdf.unlock", { id: this.doc, password });
            if (!result.locked) {
                this.password = password;
            }
        }
        return result?.files;
    }

    // Get the pages of new files.
    addFiles(files) {
        return files.flatMap(file => {
            const index = this.files.push(file) - 1;
            return Array.from({ length: file.count }, (_, page) => ({
                key: index + "/" + page, file: index, page, turns: 0, marks: [],
                size: { width: file.width, height: file.height, known: page === 0 },
            }));
        });
    }

    // A page as it will look like. The width is the one of the picture.
    sheet(page, width, lazy = true) {
        const image = el("img", { alt: "", draggable: false });
        const paper = el("div.paper", {}, image);
        const sheet = el("div.sheet", {}, paper);
        const resize = () => {
            const turned = page.turns % 2 === 1;
            const ratio = page.size.width / page.size.height;
            const shown = turned ? 1 / ratio : ratio;
            sheet.style.aspectRatio = shown;
            // Only used where the whole page has to be visible.
            sheet.style.setProperty("--fit", "min(100cqw, " + 100 * shown + "cqh)");
            sheet.style.setProperty("--small", Math.min(100, 100 * shown * 4 / 3) + "%");
            paper.style.width = turned ? 100 / shown + "%" : "100%";
            paper.style.height = turned ? 100 * shown + "%" : "100%";
            paper.style.transform = "translate(-50%, -50%) rotate(" + page.turns * 90 + "deg)";
            paper.querySelectorAll("svg").forEach(old => old.remove());
            paper.append(...drawMarks(page.marks, this.doc, ratio));
            page.found?.length && paper.append(this.drawFound(page));
        };
        sheet.resize = resize;
        resize();
        image.onload = () => {
            if (!page.size.known) {
                Object.assign(page.size, { width: image.naturalWidth, height: image.naturalHeight, known: true });
                resize();
            }
            sheet.classList.add("loaded");
        };
        sheet.load = () => image.src ||= "/pdf?id=" + encodeURIComponent(this.doc + "/" + page.key + "/" + Math.round(width));
        sheet.unload = () => {
            image.removeAttribute("src");
            sheet.classList.remove("loaded");
        };
        lazy ? this.observer.observe(sheet) : sheet.load();
        return sheet;
    }

    fill(...content) {
        this.observer.disconnect();
        this.sheets = null;
        super.fill(...content);
    }

    // Reading.

    showPages(index = 0) {
        const width = Math.min(1600, this.dialog.element.clientWidth * devicePixelRatio);
        const counter = el("div.counter", {}, "");
        const list = el("div.sheets", {});
        const count = () => {
            const middle = list.scrollTop + list.clientHeight / 2;
            const sheets = [...list.children];
            const current = sheets.findIndex(sheet => sheet.offsetTop - list.offsetTop + sheet.offsetHeight > middle);
            counter.textContent = (current < 0 ? sheets.length : current + 1) + " / " + sheets.length;
        };
        list.addEventListener("scroll", count);
        this.fill(this.name, () => this.dialog.close(),
            [iconButton("Chercher dans le document", "search", () => this.showSearch()), this.openWith, button("main", "Modifier", () => this.showGrid())],
            list);
        // The observer needs to know what is visible.
        list.append(...this.pages.map((page, i) => {
            const sheet = this.sheet(page, width);
            sheet.setAttribute("role", "button");
            sheet.setAttribute("aria-label", "Page " + (i + 1));
            sheet.onclick = () => this.showPage(i);
            return sheet;
        }));
        this.dialog.element.append(counter);
        this.sheets = list;
        list.children[index]?.scrollIntoView({ block: index ? "center" : "start" });
        count();
    }

    // Searching. The pages stay where they are.

    showSearch() {
        const { element } = this.dialog;
        const header = element.querySelector("header");
        const count = el("span.count", { role: "status" });
        const input = el("input", { type: "text", value: this.query, placeholder: "Chercher", "aria-label": "Chercher dans le document",
            spellcheck: false, autocomplete: "off", enterKeyHint: "search" });
        const previous = iconButton("Résultat précédent", "up", () => step(-1));
        const next = iconButton("Résultat suivant", "down", () => step(1));
        let matches = [];
        let current = 0;
        let timer = 0;

        const show = hasText => {
            previous.disabled = next.disabled = matches.length < 2;
            count.textContent = matches.length ? current + 1 + " / " + matches.length : this.query.trim() ? "0" : "";
            const found = new Map();
            matches.forEach((match, i) => {
                const key = match.file + "/" + match.page;
                found.set(key, [...found.get(key) ?? [], { boxes: match.boxes, isCurrent: i === current }]);
            });
            this.pages.forEach((page, i) => {
                const before = page.found;
                page.found = found.get(page.key);
                if (before || page.found) {
                    this.sheets.children[i].resize();
                }
            });
            if (hasText === false) {
                toast("Ce PDF n'a pas de texte : c'est sans doute un scan ou une photo.");
            }
            const match = matches[current];
            const index = match && this.pages.findIndex(page => page.key === match.file + "/" + match.page);
            if (match && index >= 0) {
                const sheet = this.sheets.children[index];
                const [left, top, right, bottom] = match.boxes[0];
                const middle = TURNS[(4 - this.pages[index].turns) % 4]([(left + right) / 2, (top + bottom) / 2])[1];
                this.sheets.scrollTop = sheet.offsetTop - this.sheets.offsetTop + middle * sheet.offsetHeight - this.sheets.clientHeight / 2;
            }
        };
        const step = offset => {
            current = (current + offset + matches.length) % matches.length;
            show();
        };
        const find = async () => {
            clearTimeout(timer);
            const query = this.query = input.value;
            try {
                const result = query.trim() ? await call("pdf.search", { id: this.doc, query }) : { matches: [], hasText: true };
                if (query === input.value && element.contains(input)) {
                    matches = result.matches;
                    current = 0;
                    show(result.hasText);
                }
            } catch (error) {
                toast(error.message);
            }
        };
        const close = () => {
            clearTimeout(timer);
            matches = [];
            this.query = "";
            show();
            element.querySelector("header").replaceWith(header);
            this.dialog.oncancel = () => this.dialog.close();
        };
        input.addEventListener("input", () => {
            clearTimeout(timer);
            timer = setTimeout(find, 250);
        });
        input.addEventListener("keydown", event => {
            if (event.key === "Enter") {
                event.preventDefault();
                input.blur();
                input.value !== this.query ? find() : matches.length > 1 && step(event.shiftKey ? -1 : 1);
            }
        });
        header.replaceWith(el("header.searchbar", {}, iconButton("Fermer la recherche", "back", close), input, count, previous, next));
        this.dialog.oncancel = close;
        this.query ? find() : input.focus();
        show();
    }

    drawFound(page) {
        const svg = svgElement("svg", { class: "found", viewBox: "0 0 1 1", preserveAspectRatio: "none" });
        for (const { boxes, isCurrent } of page.found) {
            for (const [left, top, right, bottom] of boxes) {
                svg.append(svgElement("rect", { class: isCurrent ? "current" : "", x: left, y: top, width: right - left, height: bottom - top }));
            }
        }
        return svg;
    }

    // Look closely at a single page.
    showPage(index) {
        const page = this.pages[index];
        if (!page) {
            return false;
        }
        const sheet = this.sheet(page, 2400, false);
        sheet.classList.add("fitted");
        this.fill("Page " + (index + 1) + " sur " + this.pages.length, () => this.showPages(index),
            button("main", "Annoter", () => new Annotator(this, index)),
            zoomable(sheet, offset => this.showPage(index + offset)));
        return true;
    }

    // Changing.

    get isChanged() {
        return this.history.length > 0 || !this.isSingle;
    }

    commit(pages, selected) {
        this.history.push({ pages: this.pages, selected: this.selected });
        this.pages = pages;
        this.selected = new Set(selected);
    }

    change(pages, selected = this.selected) {
        this.commit(pages, selected);
        this.showGrid();
    }

    undo() {
        const last = this.history.pop();
        if (last) {
            Object.assign(this, last);
            this.showGrid();
        }
    }

    async leaveGrid() {
        if (this.isChanged && !await confirmDialog("Abandonner vos changements ?",
            this.isSingle ? "Le PDF restera comme avant." : "Le nouveau PDF ne sera pas créé.", "Abandonner")) {
            return;
        }
        if (!this.isSingle) {
            return this.dialog.close();
        }
        if (this.history.length) {
            this.pages = this.history[0].pages;
            this.history = [];
        }
        this.selected.clear();
        this.showPages();
    }

    showGrid() {
        const scroll = this.dialog.element.querySelector(".pdf-grid")?.scrollTop ?? 0;
        const { selected } = this;
        const some = selected.size > 0;
        const grid = el("div.pdf-grid", { role: "group", "aria-label": "Pages" });
        const toggle = key => {
            selected.has(key) ? selected.delete(key) : selected.add(key);
            this.showGrid();
        };

        this.fill(some ? plural(selected.size, "1 page choisie", "%d pages choisies") : "Modifier", () => this.leaveGrid(),
            [
                this.history.length > 0 && iconButton("Annuler le dernier changement", "undo", () => this.undo()),
                button("main", "Enregistrer", () => this.save()),
            ].filter(Boolean),
            grid,
            !some && el("p.soft", {}, "Touchez une page. Annoter sert à écrire, cocher, surligner, dessiner, signer ou ajouter une image."),
            el("div.buttons", {},
                toolButton("Tourner", "turn", () => this.change(this.pages.map(page =>
                    selected.has(page.key) ? { ...page, turns: (page.turns + 1) % 4 } : page)), !some),
                toolButton("Déplacer", "move", () => this.move(), !some || selected.size === this.pages.length),
                toolButton("Annoter", "edit", () =>
                    new Annotator(this, this.pages.findIndex(page => selected.has(page.key))), selected.size !== 1),
                toolButton("Supprimer", "delete", () => this.remove(), !some)));
        grid.append(...this.pages.map((page, i) => {
            const sheet = this.sheet(page, 320);
            return el("button", {
                type: "button",
                "aria-pressed": selected.has(page.key),
                "aria-label": "Page " + (i + 1),
                onclick: () => toggle(page.key),
            }, el("div.fit", {}, sheet), el("span", {}, i + 1));
        }), el("button.more", { type: "button", onclick: () => this.add() }, icon("add"), "Ajouter"));
        grid.scrollTop = scroll;
    }

    remove() {
        const pages = this.pages.filter(page => !this.selected.has(page.key));
        if (!pages.length) {
            return toast("Un PDF doit garder au moins une page.");
        }
        // This can be undone, so nobody has to be asked.
        this.change(pages, []);
    }

    async move() {
        const moved = this.pages.filter(page => this.selected.has(page.key));
        const others = this.pages.filter(page => !this.selected.has(page.key));
        const dialog = new Dialog();
        const last = others.length + 1;
        const position = field("Nouvelle position (de 1 à " + last + ")", { inputMode: "numeric", value: String(this.pages.indexOf(moved[0]) + 1) });
        dialog.show(plural(moved.length, "Déplacer la page", "Déplacer les %d pages"), [
            position.element,
            el("div.swatches", {},
                button("tonal", "Au début", () => dialog.close(1)),
                button("tonal", "À la fin", () => dialog.close(last))),
        ], [
            button("text", "Annuler", () => dialog.close()),
            button("main", "Déplacer", () => {
                const value = Number(position.input.value);
                Number.isInteger(value) && value >= 1 && value <= last
                    ? dialog.close(value) : dialog.fail("Écrivez un nombre de 1 à " + last + ".");
            }),
        ]);
        position.input.select();
        const result = await dialog.done;
        if (result) {
            this.change([...others.slice(0, result - 1), ...moved, ...others.slice(result - 1)]);
        }
    }

    async add() {
        const dialog = new Dialog();
        dialog.show("Ajouter des pages", el("div.choices", {},
            button("tonal", "Un PDF ou une image", () => dialog.close("file"), "file"),
            button("tonal", "Scanner une feuille", () => dialog.close("scan"), "camera")),
        [button("text", "Annuler", () => dialog.close())]);
        const choice = await dialog.done;
        const insert = files => {
            if (files.length) {
                const pages = this.addFiles(files);
                // After the last page that is selected.
                const index = this.pages.findLastIndex(page => this.selected.has(page.key)) + 1 || this.pages.length;
                this.change([...this.pages.slice(0, index), ...pages, ...this.pages.slice(index)], pages.map(page => page.key));
            }
        };
        if (choice === "file") {
            let files = [];
            await this.run("Un instant…", async () => files = await this.unlock(await call("pdf.add", { id: this.doc })) ?? []);
            insert(files);
        } else if (choice === "scan") {
            scanDocument(this.target, async () => insert((await call("pdf.addScan", { id: this.doc })).files));
        }
    }

    // Saving.

    get target() {
        return currentDir() ?? parentOf(this.ids[0]);
    }

    async save() {
        const target = this.isSingle ? parentOf(this.ids[0]) : this.target;
        const dialog = new Dialog();
        const name = field("Nom de la copie", { value: this.name.replace(/\.pdf$/i, "") + (this.isSingle ? " modifié" : "") });
        name.element.firstChild.textContent = this.isSingle ? "Nom de la copie" : "Nom";
        const shrink = el("input", { type: "checkbox" });
        const known = this.isSingle && this.password || "";
        const protect = el("input", { type: "checkbox", checked: !!known, onchange: () => {
            secrets.hidden = !protect.checked;
            protect.checked && password.input.focus();
        } });
        const password = field("Mot de passe", { type: "password", value: known }, "Au moins 8 caractères.");
        const again = field("Confirmez le mot de passe", { type: "password", value: known });
        const secrets = el("div.secrets", { hidden: !known }, password.element, again.element,
            el("p.soft", {}, "Si vous l'oubliez, ce PDF ne pourra plus être ouvert, même par vous. Ne l'envoyez pas dans le même message que le PDF."));

        const isReady = () => {
            if (protect.checked && password.input.value !== known && password.input.value.length < 8) {
                dialog.fail("Le mot de passe doit avoir au moins 8 caractères.");
            } else if (protect.checked && !password.input.value) {
                dialog.fail("Choisissez un mot de passe.");
            } else if (protect.checked && password.input.value !== again.input.value) {
                dialog.fail("Les deux mots de passe sont différents.");
            } else {
                return true;
            }
        };
        const save = replace => dialog.run(async () => dialog.close(await call("pdf.save", {
            doc: this.doc, name: name.input.value, target, replace,
            shrink: shrink.checked, password: protect.checked ? password.input.value : "",
            pages: this.pages.map(({ file, page, turns, marks }) => ({
                file, page, turns,
                marks: marks.map(({ box, strokes, highlight, text, color, image }) => ({ box, strokes, highlight, text, color, image })),
            })),
        })));
        const certified = this.pages.some(page => this.files[page.file].certified);
        dialog.show("Enregistrer le PDF", [
            name.element,
            el("label.check", {}, shrink, "Réduire la taille (images un peu moins nettes)"),
            el("label.check", {}, protect, "Protéger par un mot de passe"),
            secrets,
            certified && el("p.soft", {}, "Ce PDF contient une signature électronique certifiée. Elle ne sera plus valable dans la version modifiée : gardez l'original."),
        ], [
            button("text", "Annuler", () => dialog.close()),
            this.isSingle && button("text", "Remplacer l'original", async () => {
                if (isReady() && await confirmDialog("Remplacer l'original ?", "« " + this.name + " » sera remplacé par la version modifiée. Vous ne pourrez pas revenir en arrière.", "Remplacer")) {
                    save(true);
                }
            }),
            button("main", this.isSingle ? "Créer une copie" : "Enregistrer", () => isReady() && save(false)),
        ].filter(Boolean));
        const result = await dialog.done;
        if (result) {
            const before = this.files.reduce((sum, file) => sum + file.size, 0);
            this.dialog.close();
            showSaved(result, !shrink.checked ? "" : result.size < before * 0.95
                ? " Taille : " + formatSize(result.size) + " au lieu de " + formatSize(before) + "."
                : " Sa taille ne peut presque pas être réduite.");
        }
    }
}

// Let the user draw a signature. The strokes are relative to its size.
async function drawSignature() {
    const dialog = new Dialog();
    let color = INKS[1][1];
    let lines = [];
    const thickness = 2.6;
    const pad = svgElement("svg", { class: "pad", role: "img", "aria-label": "Signature" });
    const draw = () => pad.replaceChildren(...lines.map(points => svgElement("path", {
        class: "stroke", d: strokePath(points), stroke: cssColor(color), "stroke-width": thickness,
    })));
    let current = null;
    const add = event => {
        const { left, top, width, height } = pad.getBoundingClientRect();
        const point = [Math.max(0, Math.min(width, event.clientX - left)), Math.max(0, Math.min(height, event.clientY - top))];
        const last = current.points.at(-1);
        if (!last || Math.hypot(point[0] - last[0], point[1] - last[1]) > 1.5) {
            current.points.push(point);
        }
    };
    pad.addEventListener("pointerdown", event => {
        if (!current) {
            pad.setPointerCapture(event.pointerId);
            current = { id: event.pointerId, points: [] };
            lines.push(current.points);
            dialog.fail("");
            add(event);
            draw();
        }
    });
    pad.addEventListener("pointermove", event => {
        if (current?.id === event.pointerId) {
            (event.getCoalescedEvents?.() ?? [event]).forEach(add);
            draw();
        }
    });
    const end = event => {
        if (current?.id === event.pointerId) {
            current = null;
        }
    };
    pad.addEventListener("pointerup", end);
    pad.addEventListener("pointercancel", end);

    const colors = swatches(INKS, color, value => {
        color = value;
        draw();
    });
    const keep = el("input", { type: "checkbox", checked: !!home.prefs.signature });
    dialog.show("Votre signature", [
        pad,
        el("div.swatches", {}, colors, button("text", "Effacer", () => {
            lines = [];
            draw();
        })),
        el("label.check", {}, keep, "La garder dans l'appli, sur cet appareil"),
        el("p.soft", {}, "C'est le dessin de votre signature, pas une signature électronique certifiée."),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Continuer", () => {
            const points = lines.flat();
            const [xs, ys] = [points.map(p => p[0]), points.map(p => p[1])];
            const [left, top] = [Math.min(...xs), Math.min(...ys)];
            const [width, height] = [Math.max(...xs) - left, Math.max(...ys) - top];
            if (width + height < 20) {
                return dialog.fail("Signez avec le doigt dans le cadre blanc.");
            }
            // Straight lines need a size too.
            const size = [Math.max(width, 10), Math.max(height, 10)];
            const round = value => Math.round(value * 1e4) / 1e4;
            const signature = {
                ratio: size[0] / size[1],
                strokes: lines.map(line => ({
                    color, width: thickness / size[0],
                    points: line.map(([x, y]) => [round((x - left) / size[0]), round((y - top) / size[1])]),
                })),
            };
            if (keep.checked || home.prefs.signature) {
                savePrefs({ signature: keep.checked ? signature : null });
            }
            dialog.close(signature);
        }),
    ]);
    // The place for signing has to be visible on low screens.
    dialog.element.scrollTop = 0;
    return dialog.done;
}
