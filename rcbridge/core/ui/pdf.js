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
function showSaved({ id, name, dir }) {
    toast("« " + (name ?? nameOf(id)) + " » est enregistré.");
    if (dir === currentDir()) {
        load();
    } else {
        go(home.common.files === dir ? { page: "common" } : { page: "dir", id: dir });
    }
}

const showPDF = (ids, name) => new PDFScreen(ids, name).open();

const BLACK = [0.07, 0.07, 0.1];
const BLUE = [0.05, 0.16, 0.55];
const cssColor = color => "rgb(" + color.map(part => Math.round(part * 255)).join(" ") + ")";

function svgElement(tag, attributes, ...children) {
    const element = document.createElementNS("http://www.w3.org/2000/svg", tag);
    Object.entries(attributes).forEach(([key, value]) => element.setAttribute(key, value));
    element.append(...children);
    return element;
}

// Every point only bends the line, which looks smoother. The same is done when
// saving.
function strokePath(points) {
    const at = ([x, y]) => x.toFixed(2) + " " + y.toFixed(2);
    const middle = i => [(points[i - 1][0] + points[i][0]) / 2, (points[i - 1][1] + points[i][1]) / 2];
    let path = "M" + at(points[0]);
    for (let i = 1; i < points.length - 1; i++) {
        path += i === 1 ? "L" + at(middle(1)) : "Q" + at(points[i - 1]) + " " + at(middle(i));
    }
    return path + "L" + at(points.at(-1));
}

// Strokes are relative to the width and the height of the box.
function drawStrokes(strokes, width, height) {
    return svgElement("svg", { class: "strokes", viewBox: "0 0 " + width + " " + height, preserveAspectRatio: "none", "aria-hidden": "true" },
        ...strokes.map(stroke => svgElement("path", {
            d: strokePath(stroke.points.map(([x, y]) => [x * width, y * height])),
            stroke: cssColor(stroke.color),
            "stroke-width": stroke.width * width,
        })));
}

class PDFScreen extends Screen {
    constructor(ids, name) {
        super(".pdf");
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
            const { doc, files } = await call("pdf.open", { ids: this.ids });
            this.doc = doc;
            if (this.closed) {
                await call("pdf.close", { id: doc });
                return;
            }
            this.pages = this.addFiles(files);
        } catch (error) {
            this.closed || this.fill(this.name, close, openWith, el("div.empty", {}, error.message));
            return;
        }
        this.isSingle ? this.showPages() : this.showGrid();
    }

    // Get the pages of new files.
    addFiles(files) {
        return files.flatMap(file => {
            const index = this.files.push(file) - 1;
            return Array.from({ length: file.count }, (_, page) => ({
                key: index + "/" + page, file: index, page, turns: 0, strokes: [],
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
            paper.querySelector("svg")?.remove();
            if (page.strokes.length) {
                paper.append(drawStrokes(page.strokes, 1000, 1000 / ratio));
            }
        };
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
            [this.openWith, button("main", "Modifier", () => this.showGrid())],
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
        list.children[index]?.scrollIntoView({ block: index ? "center" : "start" });
        count();
    }

    // Look closely at a single page.
    showPage(index) {
        const page = this.pages[index];
        if (!page) {
            return false;
        }
        const sheet = this.sheet(page, 2400, false);
        sheet.classList.add("fitted");
        this.fill("Page " + (index + 1) + " sur " + this.pages.length, () => this.showPages(index), null,
            zoomable(sheet, offset => this.showPage(index + offset)));
        return true;
    }

    // Changing.

    get isChanged() {
        return this.history.length > 0 || !this.isSingle;
    }

    change(pages, selected = this.selected) {
        this.history.push({ pages: this.pages, selected: this.selected });
        this.pages = pages;
        this.selected = new Set(selected);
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
            !some && el("p.soft", {}, "Touchez une ou plusieurs pages, puis choisissez quoi faire."),
            el("div.buttons", {},
                toolButton("Tourner", "turn", () => this.change(this.pages.map(page =>
                    selected.has(page.key) ? { ...page, turns: (page.turns + 1) % 4 } : page)), !some),
                toolButton("Déplacer", "move", () => this.move(), !some || selected.size === this.pages.length),
                toolButton("Signer", "edit", () => this.sign(), selected.size !== 1),
                toolButton("Supprimer", "delete", () => this.remove(), !some)));
        this.dialog.element.querySelector("header .main").disabled = !this.isChanged;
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
            await this.run("Un instant…", async () => files = await call("pdf.add", { id: this.doc }));
            insert(files);
        } else if (choice === "scan") {
            scanDocument(this.target, async () => insert(await call("pdf.addScan", { id: this.doc })));
        }
    }

    // Signing.

    async sign() {
        const page = this.pages.find(page => this.selected.has(page.key));
        const signature = home.prefs.signature ?? await drawSignature();
        if (signature) {
            this.placeSignature(page, signature);
        }
    }

    placeSignature(page, signature) {
        const sheet = this.sheet(page, 1600, false);
        sheet.classList.add("fitted");
        const mark = el("div.mark", {}, drawStrokes(signature.strokes, 1000, 1000 / signature.ratio), el("div.grip"));
        sheet.append(mark);
        // Relative to the page as it is shown.
        const place = { x: 0.52, y: null, width: 0.36 };
        const height = () => place.width / signature.ratio * sheet.clientWidth / sheet.clientHeight;
        const draw = () => {
            // It must stay on the page.
            const limit = Math.min(1, place.width / height());
            // Where signatures usually are.
            place.y ??= 0.94 - height();
            place.width = Math.max(0.08, Math.min(limit, place.width));
            place.x = Math.max(0, Math.min(1 - place.width, place.x));
            place.y = Math.max(0, Math.min(1 - height(), place.y));
            Object.assign(mark.style, {
                left: 100 * place.x + "%", top: 100 * place.y + "%",
                width: 100 * place.width + "%", height: 100 * height() + "%",
            });
        };
        let drag = null;
        sheet.addEventListener("pointerdown", event => {
            if (!drag && mark.contains(event.target)) {
                sheet.setPointerCapture(event.pointerId);
                drag = { id: event.pointerId, x: event.clientX, y: event.clientY, start: { ...place }, resize: event.target.matches(".grip") };
            }
        });
        sheet.addEventListener("pointermove", event => {
            if (drag?.id !== event.pointerId) {
                return;
            }
            const dx = (event.clientX - drag.x) / sheet.clientWidth;
            const dy = (event.clientY - drag.y) / sheet.clientHeight;
            if (drag.resize) {
                place.width = Math.min(drag.start.width + dx, 1 - place.x);
            } else {
                place.x = drag.start.x + dx;
                place.y = drag.start.y + dy;
            }
            draw();
        });
        const end = event => {
            if (drag?.id === event.pointerId) {
                drag = null;
            }
        };
        sheet.addEventListener("pointerup", end);
        sheet.addEventListener("pointercancel", end);

        this.fill("Placer la signature", () => this.showGrid(), button("main", "Signer", () => {
            const strokes = signature.strokes.map(stroke => ({
                color: stroke.color,
                width: stroke.width * place.width * (page.turns % 2 ? page.size.height / page.size.width : 1),
                points: stroke.points.map(([x, y]) => {
                    const [u, v] = [place.x + x * place.width, place.y + y * height()];
                    return [[u, v], [v, 1 - u], [1 - u, 1 - v], [1 - v, u]][page.turns];
                }),
            }));
            this.change(this.pages.map(other => other === page ? { ...page, strokes: [...page.strokes, ...strokes] } : other));
        }), el("div.stage", {}, sheet),
        el("p.soft", {}, "Faites glisser la signature. Le rond bleu change sa taille."),
        el("div.buttons", {}, button("text", "Changer de signature", async () => {
            const other = await drawSignature();
            other && this.placeSignature(page, other);
        }, "edit")));
        new ResizeObserver(draw).observe(sheet);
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
        const save = replace => dialog.run(async () => dialog.close(await call("pdf.save", {
            doc: this.doc, name: name.input.value, target, replace,
            pages: this.pages.map(({ file, page, turns, strokes }) => ({ file, page, turns, strokes })),
        })));
        const certified = this.pages.some(page => this.files[page.file].certified);
        dialog.show("Enregistrer le PDF", [
            name.element,
            certified && el("p.soft", {}, "Ce PDF contient une signature électronique certifiée. Elle ne sera plus valable dans la version modifiée : gardez l'original."),
        ], [
            button("text", "Annuler", () => dialog.close()),
            this.isSingle && button("text", "Remplacer l'original", async () => {
                if (await confirmDialog("Remplacer l'original ?", "« " + this.name + " » sera remplacé par la version modifiée. Vous ne pourrez pas revenir en arrière.", "Remplacer")) {
                    save(true);
                }
            }),
            button("main", this.isSingle ? "Créer une copie" : "Enregistrer", () => save(false)),
        ].filter(Boolean));
        const result = await dialog.done;
        if (result) {
            this.dialog.close();
            showSaved(result);
        }
    }
}

// Let the user draw a signature. The strokes are relative to its size.
async function drawSignature() {
    const dialog = new Dialog();
    let color = BLUE;
    let lines = [];
    const thickness = 2.6;
    const pad = svgElement("svg", { class: "pad strokes", role: "img", "aria-label": "Signature" });
    const draw = () => pad.replaceChildren(...lines.map(points => svgElement("path", {
        d: strokePath(points), stroke: cssColor(color), "stroke-width": thickness,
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

    const colors = [[BLUE, "Bleu"], [BLACK, "Noir"]].map(([value, label]) => el("button.chip", {
        type: "button", "aria-pressed": value === color,
        onclick: event => {
            color = value;
            colors.forEach(chip => chip.setAttribute("aria-pressed", chip === event.currentTarget));
            draw();
        },
    }, label));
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
