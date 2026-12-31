// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Scanning documents with the camera of the phone, see scan.go. The photos are
// only on the phone and are deleted when the document is saved.

const SCAN_MODES = [["color", "Couleur"], ["gray", "Gris"], ["ink", "Noir et blanc"], ["photo", "Photo"]];

let scan = null;

const scanImage = (page, kind = page.version) => "/scan?id=" + encodeURIComponent(page.id + "/" + kind);

async function scanDocument() {
    const target = currentDir();
    if (!target || scan) {
        return;
    }
    // Something may have been left over if Android has closed the app.
    if (await attempt(() => call("scan.start", { id: target }))) {
        scan = new Scan();
        await scan.take();
    }
}

// Android may close the app while the camera is open.
async function continueScan() {
    const session = onPhone() && !home.broken && await call("scan").catch(() => null);
    if (session && !scan) {
        scan = new Scan();
        scan.session = session;
        scan.showPages();
        toast("Votre scan n'était pas encore enregistré. Vous pouvez continuer.");
    }
}

class Scan {
    constructor() {
        this.session = { pages: [] };
        this.index = 0;
        this.dialog = new Dialog(".viewer.scan");
        this.dialog.onclose = () => scan = null;
    }

    get page() {
        return this.session.pages[this.index];
    }

    fill(title, onback, action, content, ...tools) {
        this.dialog.oncancel = onback;
        this.dialog.element.replaceChildren(
            el("header", {}, iconButton("Retour", "back", () => this.dialog.locked || onback()), el("h1", {}, title), action),
            content,
            el("div.tools", {}, tools));
    }

    // Nothing else is possible until this is done.
    async run(text, block) {
        if (this.dialog.locked) {
            return false;
        }
        this.dialog.locked = true;
        const cover = el("div.cover", {}, el("div.waiting", { role: "status" }, el("span.spinner"), text));
        this.dialog.element.append(cover);
        try {
            await block();
            return true;
        } catch (error) {
            toast(error.message, 8000);
            return false;
        } finally {
            this.dialog.locked = false;
            cover.remove();
        }
    }

    // Take a photo for a new page or instead of an old one.
    async take(replace) {
        const known = this.session.pages.map(page => page.id);
        if (!known.length) {
            this.fill("Scanner un document", () => this.leave(), null, el("div.stage"));
        }
        await this.run("Appareil photo…", async () => {
            this.session = await call("scan.photo", replace ? { id: replace.id } : {});
        });
        const added = this.session.pages.findIndex(page => !known.includes(page.id));
        if (added >= 0) {
            this.index = added;
            this.showCorners();
        } else if (!this.session.pages.length) {
            this.leave();
        }
    }

    async change(values) {
        return this.run("Un instant…", async () => {
            this.session = await call("scan.change", { id: this.page.id, ...values });
        });
    }

    // Close without saving.
    async leave() {
        if (this.session.pages.length && !await confirmDialog("Abandonner ce scan ?",
            plural(this.session.pages.length, "La page scannée ne sera pas enregistrée.", "Les %d pages scannées ne seront pas enregistrées."), "Abandonner")) {
            return;
        }
        this.dialog.close();
        await attempt(() => call("scan.cancel"));
    }

    showCorners() {
        const page = this.page;
        const editor = cornerEditor(page, valid => next.disabled = !valid);
        const next = button("main", "Continuer", async () => {
            const old = JSON.stringify(page.corners);
            if (JSON.stringify(editor.corners) === old || await this.change({ corners: editor.corners })) {
                this.showPages();
            }
        });
        this.fill("Ajuster les coins", () => this.showPages(), next, editor.element,
            el("p.soft", {}, page.found
                ? "Faites glisser les coins s'ils ne sont pas sur ceux de la feuille."
                : "La feuille n'a pas été trouvée. Faites glisser les quatre coins sur les siens."),
            el("div.buttons", {},
                button("text", "Reprendre la photo", () => this.take(page), "camera"),
                button("text", "Photo entière", () => editor.set([[0, 0], [1, 0], [1, 1], [0, 1]]), "all")));
    }

    showPages() {
        const { pages } = this.session;
        this.index = Math.min(this.index, pages.length - 1);
        const page = this.page;
        const select = index => {
            if (!pages[index]) {
                return false;
            }
            this.index = index;
            this.showPages();
            return true;
        };

        const image = el("img", { alt: "Page " + (this.index + 1), draggable: false, src: scanImage(page) });
        const stage = zoomable(image, offset => select(this.index + offset));
        stage.classList.add("loading");
        image.onload = () => stage.classList.remove("loading");
        image.onerror = () => {
            stage.classList.remove("loading");
            toast("Cette page ne peut pas être affichée. Reprenez la photo.");
        };

        const thumbs = el("div.pages", {}, pages.map((other, index) => el("button", {
            type: "button",
            "aria-label": "Page " + (index + 1),
            "aria-pressed": index === this.index,
            onclick: () => index === this.index || select(index),
        }, el("img", { alt: "", draggable: false, loading: "lazy", src: scanImage(other) }), el("span", {}, index + 1))),
        el("button.more", { type: "button", onclick: () => this.take() }, icon("add"), "Page"));

        this.fill(plural(pages.length, "Scan : 1 page", "Scan : page " + (this.index + 1) + " sur %d"), () => this.leave(),
            button("main", "Enregistrer", () => this.save()), stage,
            el("div.modes", { role: "group", "aria-label": "Aspect" }, SCAN_MODES.map(([mode, label]) => el("button.chip", {
                type: "button",
                "aria-pressed": page.mode === mode,
                onclick: async () => mode !== page.mode && await this.change({ mode }) && this.showPages(),
            }, label))),
            thumbs,
            el("div.buttons", {}, [
                ["Coins", "crop", () => this.showCorners()],
                ["Tourner", "turn", async () => await this.change({ turns: page.turns + 1 }) && this.showPages()],
                ["Reprendre", "camera", () => this.take(page)],
                ["Supprimer", "delete", () => this.removePage()],
            ].map(([label, iconName, onclick]) => el("button.tool", { type: "button", onclick }, icon(iconName), label))));
        thumbs.querySelector("[aria-pressed=true]")?.scrollIntoView({ block: "nearest", inline: "center" });
    }

    async removePage() {
        if (this.session.pages.length === 1) {
            return this.leave();
        }
        if (await confirmDialog("Supprimer cette page ?", "La page " + (this.index + 1) + " sera retirée du scan.", "Supprimer")
            && await this.run("Un instant…", async () => {
                this.session = await call("scan.remove", { id: this.page.id });
            })) {
            this.showPages();
        }
    }

    async save() {
        const { target } = this.session;
        const place = placeOf(target);
        const folder = home.common.files === target ? "Dossier commun" : place?.id === target ? place.name : nameOf(target);
        const now = new Date();
        const date = [now.getFullYear(), now.getMonth() + 1, now.getDate()].map(part => String(part).padStart(2, "0")).join("-");

        const dialog = new Dialog();
        const name = field("Nom", { value: this.name ?? "Scan " + date });
        const elsewhere = button("text", "Enregistrer ailleurs…", () => dialog.run(async () => {
            if (await call("scan.export", { name: name.input.value })) {
                dialog.close({});
            }
        }));
        elsewhere.hidden = true;
        dialog.show("Enregistrer le scan", [
            name.element,
            el("p.soft", {}, "Un fichier PDF sera créé dans « " + folder + " »."),
        ], [
            elsewhere,
            button("text", "Annuler", () => dialog.close()),
            button("main", "Enregistrer", () => dialog.run(async () => {
                try {
                    dialog.close(await call("scan.save", { name: name.input.value }));
                } catch (error) {
                    // The cloud may not be available.
                    elsewhere.hidden = error.message.startsWith("Ce nom");
                    throw error;
                }
            })),
        ]);
        name.input.select();
        this.saving = dialog;
        const result = await dialog.done;
        this.saving = null;
        this.name = name.input.value;
        if (!result) {
            return;
        }

        this.dialog.close();
        toast(result.name ? "« " + result.name + " » est enregistré." : "Le scan est enregistré.");
        if (!result.dir) {
            return;
        }
        if (result.dir === currentDir()) {
            load();
        } else {
            go(home.common.files === result.dir ? { page: "common" } : { page: "dir", id: result.dir });
        }
    }

    progress({ page, pages }) {
        const waiting = this.saving?.element.querySelector(".waiting");
        if (waiting && pages > 1) {
            waiting.lastChild.textContent = page < pages ? "Page " + page + " sur " + pages + "…" : "Enregistrement…";
        }
    }
}

// The corners can be moved from everywhere near them, so that the finger doesn't
// hide them. What is below is also shown larger.
function cornerEditor(page, onchange) {
    const svg = (tag, attributes) => {
        const element = document.createElementNS("http://www.w3.org/2000/svg", tag);
        Object.entries(attributes).forEach(([key, value]) => element.setAttribute(key, value));
        return element;
    };
    const image = el("img", { alt: "Photo", draggable: false, src: scanImage(page, "photo") });
    const outline = svg("polygon", {});
    const handles = page.corners.map(() => svg("circle", { r: 13 }));
    const overlay = svg("svg", { "aria-hidden": "true" });
    overlay.append(outline, ...handles);
    const loupe = el("div.loupe", { hidden: true });
    loupe.style.backgroundImage = "url(\"" + scanImage(page, "photo") + "\")";
    const element = el("div.stage.corners", {}, image, overlay, loupe);
    const editor = { element, corners: page.corners.map(corner => ({ ...corner })) };

    // Where the photo is inside of the stage.
    let box = { x: 0, y: 0, width: 1, height: 1 };
    const isValid = () => editor.corners.every((corner, i) => {
        const [previous, next] = [editor.corners[(i + 3) % 4], editor.corners[(i + 1) % 4]];
        return (next.x - corner.x) * (previous.y - corner.y) - (next.y - corner.y) * (previous.x - corner.x) > 0.001;
    });
    const draw = () => {
        const points = editor.corners.map(({ x, y }) => [box.x + x * box.width, box.y + y * box.height]);
        outline.setAttribute("points", points.join(" "));
        points.forEach(([x, y], i) => {
            handles[i].setAttribute("cx", x);
            handles[i].setAttribute("cy", y);
        });
        overlay.classList.toggle("wrong", !isValid());
    };
    const resize = () => {
        // The handles must not be at the edge, which is used for going back.
        const margin = 22;
        const [width, height] = [element.clientWidth - 2 * margin, element.clientHeight - 2 * margin];
        const scale = Math.min(width / page.width, height / page.height);
        box = { width: page.width * scale, height: page.height * scale };
        box.x = margin + (width - box.width) / 2;
        box.y = margin + (height - box.height) / 2;
        Object.assign(image.style, { left: box.x + "px", top: box.y + "px", width: box.width + "px", height: box.height + "px" });
        draw();
    };
    new ResizeObserver(resize).observe(element);

    let drag = null;
    const magnify = corner => {
        const zoom = 2.5;
        const size = 120;
        // Not below the finger.
        loupe.classList.toggle("right", corner.x < 0.5);
        loupe.style.backgroundSize = box.width * zoom + "px " + box.height * zoom + "px";
        loupe.style.backgroundPosition = (size / 2 - corner.x * box.width * zoom) + "px " + (size / 2 - corner.y * box.height * zoom) + "px";
    };
    element.addEventListener("pointerdown", event => {
        if (drag) {
            return;
        }
        const { left, top } = element.getBoundingClientRect();
        const distances = editor.corners.map(({ x, y }) =>
            Math.hypot(event.clientX - left - box.x - x * box.width, event.clientY - top - box.y - y * box.height));
        const nearest = distances.indexOf(Math.min(...distances));
        if (distances[nearest] > 90) {
            return;
        }
        element.setPointerCapture(event.pointerId);
        drag = { id: event.pointerId, corner: editor.corners[nearest], x: event.clientX, y: event.clientY };
        handles[nearest].classList.add("active");
        magnify(drag.corner);
        loupe.hidden = false;
    });
    element.addEventListener("pointermove", event => {
        if (drag?.id !== event.pointerId) {
            return;
        }
        // The position that is outside counts too, so that the finger and the
        // corner stay together.
        const move = (key, delta) => {
            drag[key + "Exact"] = (drag[key + "Exact"] ?? drag.corner[key]) + delta;
            drag.corner[key] = Math.max(0, Math.min(1, drag[key + "Exact"]));
        };
        move("x", (event.clientX - drag.x) / box.width);
        move("y", (event.clientY - drag.y) / box.height);
        drag.x = event.clientX;
        drag.y = event.clientY;
        magnify(drag.corner);
        draw();
    });
    const end = event => {
        if (drag?.id === event.pointerId) {
            drag = null;
            loupe.hidden = true;
            handles.forEach(handle => handle.classList.remove("active"));
            onchange(isValid());
        }
    };
    element.addEventListener("pointerup", end);
    element.addEventListener("pointercancel", end);

    editor.set = corners => {
        editor.corners.forEach((corner, i) => [corner.x, corner.y] = corners[i]);
        draw();
        onchange(true);
    };
    return editor;
}
