// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Writing and drawing on a page of a PDF file, see pdfmarks.go. A mark is
// something that can be moved later. Its box has the positions of the top left,
// top right, and bottom left corner relative to the size of the page.

const INKS = [["Noir", [0.07, 0.07, 0.1]], ["Bleu", [0.05, 0.16, 0.55]], ["Rouge", [0.8, 0.08, 0.1]]];
const HIGHLIGHTS = [["Jaune", [1, 0.93, 0.25]], ["Vert", [0.6, 0.95, 0.5]], ["Rose", [1, 0.65, 0.8]]];
const CHECKS = {
    "Coche": [[[0, 0.55], [0.36, 0.95], [1, 0]]],
    "Croix": [[[0, 0], [1, 1]], [[1, 0], [0, 1]]],
};
const THICKNESS = [["Fin", 0.0035], ["Épais", 0.009]];

// What was used last, so that forms can be filled out quickly.
const pen = { ink: INKS[0][1], highlight: HIGHLIGHTS[0][1], thickness: THICKNESS[0][1], check: "Coche", checkSize: 0.026, textSize: 0.021 };

const cssColor = color => "rgb(" + color.map(part => Math.round(part * 255)).join(" ") + ")";
const isSameColor = (a, b) => a.every((part, i) => part === b[i]);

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

function markElement(mark, doc, pageWidth, pageHeight) {
    const [origin, right, down] = mark.box.map(([x, y]) => [x * pageWidth, y * pageHeight]);
    const [ax, ay, bx, by] = [right[0] - origin[0], right[1] - origin[1], down[0] - origin[0], down[1] - origin[1]];
    const [width, height] = [Math.hypot(ax, ay), Math.hypot(bx, by)];
    const content = mark.image
        ? [svgElement("image", { href: "/pdf?id=" + encodeURIComponent(doc + "/image/" + mark.image), width, height, preserveAspectRatio: "none" })]
        : mark.text
            ? [svgElement("path", {
                d: mark.outline.path, fill: cssColor(mark.color),
                transform: "scale(" + width / mark.outline.width / 100 + " " + height / mark.outline.height / 100 + ")",
            })]
            : mark.strokes.map(stroke => svgElement("path", {
                class: "stroke",
                d: strokePath(stroke.points.map(([x, y]) => [x * width, y * height])),
                stroke: cssColor(stroke.color),
                "stroke-width": stroke.width * width,
            }));
    return svgElement("g", {
        transform: "matrix(" + [ax / width, ay / width, bx / height, by / height, ...origin].join(" ") + ")",
    }, ...content);
}

// Highlighters are below everything else and don't hide the text of the page.
function drawMarks(marks, doc, ratio) {
    return [true, false].flatMap(highlight => {
        const some = marks.filter(mark => !!mark.highlight === highlight);
        return some.length ? [svgElement("svg", {
            class: highlight ? "marks highlights" : "marks", viewBox: "0 0 1000 " + 1000 / ratio,
            preserveAspectRatio: "none", "aria-hidden": "true",
        }, ...some.map(mark => markElement(mark, doc, 1000, 1000 / ratio)))] : [];
    });
}

// Pages can be turned after something was put on them. Marks belong to the page
// before it was turned.
const TURNS = [([x, y]) => [x, y], ([x, y]) => [y, 1 - x], ([x, y]) => [1 - x, 1 - y], ([x, y]) => [1 - y, x]];
const toPage = (mark, turns) => ({ ...mark, box: mark.box.map(TURNS[turns]) });
const toScreen = (mark, turns) => ({ ...mark, box: mark.box.map(TURNS[(4 - turns) % 4]) });

function bounds({ box: [origin, right, down] }) {
    const corners = [origin, right, down, [right[0] + down[0] - origin[0], right[1] + down[1] - origin[1]]];
    const [xs, ys] = [corners.map(c => c[0]), corners.map(c => c[1])];
    const [left, top] = [Math.min(...xs), Math.min(...ys)];
    return { left, top, width: Math.max(...xs) - left, height: Math.max(...ys) - top };
}

const moveBox = (box, dx, dy) => box.map(([x, y]) => [x + dx, y + dy]);
const scaleBox = (box, factor, x, y) => box.map(corner => [x + (corner[0] - x) * factor, y + (corner[1] - y) * factor]);

// Turn lines on the page into a mark. Positions and widths are relative to the
// width of the page.
function strokesMark(lines, width, color, ratio, more = {}) {
    const points = lines.flat();
    const [xs, ys] = [points.map(p => p[0]), points.map(p => p[1])];
    const [left, top] = [Math.min(...xs), Math.min(...ys)];
    // Straight lines need a size too.
    const [w, h] = [Math.max(Math.max(...xs) - left, 0.004), Math.max(Math.max(...ys) - top, 0.004)];
    const round = value => Math.round(value * 1e4) / 1e4;
    return {
        box: [[left, top * ratio], [left + w, top * ratio], [left, (top + h) * ratio]],
        strokes: lines.map(line => ({ color, width: width / w, points: line.map(([x, y]) => [round((x - left) / w), round((y - top) / h)]) })),
        ...more,
    };
}

function swatches(colors, current, onchange) {
    const buttons = colors.map(([label, color]) => el("button.swatch", {
        type: "button", title: label, "aria-label": label, "aria-pressed": isSameColor(color, current),
        onclick: event => {
            buttons.forEach(item => item.setAttribute("aria-pressed", item === event.currentTarget));
            onchange(color);
        },
    }, el("span", {})));
    buttons.forEach((item, i) => item.firstChild.style.background = cssColor(colors[i][1]));
    return buttons;
}

function chips(names, current, onchange) {
    const buttons = names.map(name => el("button.chip", {
        type: "button", "aria-pressed": name === current,
        onclick: event => {
            buttons.forEach(item => item.setAttribute("aria-pressed", item === event.currentTarget));
            onchange(name);
        },
    }, name));
    return buttons;
}

// Returns a text, its color, and how it looks like.
async function askText(old) {
    const dialog = new Dialog();
    let color = old?.color ?? pen.ink;
    const input = el("textarea", { rows: 3, maxLength: 2000, "aria-label": "Texte", autocapitalize: "sentences" });
    input.value = old?.text ?? "";
    dialog.show(old ? "Modifier le texte" : "Écrire sur la page", [
        el("label.field", {}, input),
        el("div.swatches", {}, swatches(INKS, color, value => color = value), button("text", "Date du jour", () => {
            input.setRangeText(new Date().toLocaleDateString("fr-FR"), input.selectionStart, input.selectionEnd, "end");
            input.focus();
        })),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Placer", () => dialog.run(async () => {
            const outline = await call("pdf.text", { text: input.value });
            pen.ink = color;
            dialog.close({ text: input.value, color, outline });
        })),
    ]);
    input.focus();
    return dialog.done;
}

// Lets the user change the marks of a single page.
class Annotator {
    constructor(screen, index) {
        this.screen = screen;
        this.index = index;
        this.page = screen.pages[index];
        this.marks = this.page.marks.map(mark => toScreen(mark, this.page.turns));
        this.history = [];
        this.mode = null;
        this.selected = -1;
        this.view = { scale: 1, x: 0, y: 0 };
        this.pointers = new Map();
        this.show();
    }

    get ratio() {
        const { width, height } = this.page.size;
        return this.page.turns % 2 ? height / width : width / height;
    }

    show() {
        const { screen, page } = this;
        // The marks are drawn separately because they change.
        this.sheet = screen.sheet({ ...page, marks: [] }, 2000, false);
        this.sheet.classList.add("fitted");
        this.paper = el("div.overlay", { role: "img", "aria-label": "Annotations" });
        this.frame = el("div.mark", { hidden: true }, el("div.grip", {}));
        this.sheet.append(this.paper, this.frame);
        this.stage = el("div.stage.annotate", {}, this.sheet);
        this.options = el("div.options", {});
        this.undoButton = iconButton("Annuler le dernier changement", "undo", () => this.undo());
        this.modes = [["Cocher", "check", "check"], ["Surligner", "highlight", "highlight"], ["Dessiner", "draw", "draw"]]
            .map(([label, iconName, mode]) => {
                const tool = toolButton(label, iconName, () => this.setMode(this.mode === mode ? null : mode));
                tool.dataset.mode = mode;
                return tool;
            });
        const [check, highlight, draw] = this.modes;
        screen.fill("Page " + (this.index + 1) + " sur " + screen.pages.length, () => this.finish(), [
            this.undoButton, button("main", "OK", () => this.finish()),
        ], this.stage, this.options, el("div.buttons", {},
            toolButton("Texte", "text", () => this.addText()), check, highlight, draw,
            toolButton("Signer", "edit", () => this.addSignature()),
            toolButton("Image", "image", () => this.addImage())));
        this.stage.addEventListener("pointerdown", event => this.down(event));
        this.stage.addEventListener("pointermove", event => this.move(event));
        this.stage.addEventListener("pointerup", event => this.up(event, true));
        this.stage.addEventListener("pointercancel", event => this.up(event, false));
        this.stage.addEventListener("wheel", event => {
            event.preventDefault();
            this.zoom(event.deltaY < 0 ? 1.2 : 1 / 1.2, event.clientX, event.clientY);
        });
        // The size may only be known now.
        this.sheet.querySelector("img").addEventListener("load", () => this.draw());
        this.draw();
        this.showOptions();
    }

    draw() {
        this.paper.replaceChildren(...drawMarks(this.current ? [...this.marks, this.current] : this.marks, this.screen.doc, this.ratio));
        this.undoButton.hidden = !this.history.length;
        const mark = this.marks[this.selected];
        this.frame.hidden = !mark;
        if (mark) {
            const { left, top, width, height } = bounds(mark);
            Object.assign(this.frame.style, { left: 100 * left + "%", top: 100 * top + "%", width: 100 * width + "%", height: 100 * height + "%" });
        }
        this.sheet.style.setProperty("--zoom", this.view.scale);
    }

    // Must be called before every change.
    remember() {
        this.history.push({ marks: this.marks, selected: this.selected });
        this.marks = [...this.marks];
    }

    undo() {
        const last = this.history.pop();
        if (last) {
            Object.assign(this, last);
            this.draw();
            this.showOptions();
        }
    }

    add(mark, select = true) {
        this.remember();
        this.marks.push(mark);
        this.select(select ? this.marks.length - 1 : -1);
    }

    select(index) {
        this.selected = index;
        if (index >= 0) {
            this.mode = null;
        }
        this.draw();
        this.showOptions();
    }

    setMode(mode) {
        this.mode = mode;
        this.select(-1);
    }

    showOptions() {
        this.modes.forEach(tool => tool.setAttribute("aria-pressed", tool.dataset.mode === this.mode));
        const mark = this.marks[this.selected];
        const ink = () => swatches(INKS, pen.ink, color => pen.ink = color);
        const content = mark ? [
            mark.text && button("text", "Modifier", () => this.changeText(), "edit"),
            mark.isSignature && button("text", "Changer", () => this.changeSignature(), "edit"),
            button("text", "Supprimer", () => {
                this.remember();
                this.marks.splice(this.selected, 1);
                this.select(-1);
            }, "delete"),
        ] : {
            check: () => [...chips(Object.keys(CHECKS), pen.check, name => pen.check = name), ...ink()],
            highlight: () => swatches(HIGHLIGHTS, pen.highlight, color => pen.highlight = color),
            draw: () => [
                ...chips(THICKNESS.map(([name]) => name), THICKNESS.find(([, value]) => value === pen.thickness)[0],
                    name => pen.thickness = THICKNESS.find(([other]) => other === name)[1]),
                ...ink(),
            ],
        }[this.mode]?.() ?? [el("span.soft", {}, this.marks.length
            ? "Touchez un ajout pour le déplacer ou le supprimer." : "Deux doigts : zoomer. Un doigt : changer de page.")];
        this.options.replaceChildren(...content.filter(Boolean));
    }

    // Where the finger is on the page.
    at(event) {
        const { left, top, width, height } = this.sheet.getBoundingClientRect();
        return [(event.clientX - left) / width, (event.clientY - top) / height];
    }

    // The middle of what is visible, and how much of the page's width that is.
    get visible() {
        const stage = this.stage.getBoundingClientRect();
        const sheet = this.sheet.getBoundingClientRect();
        const clamp = value => Math.max(0, Math.min(1, value));
        const [left, right] = [stage.left, stage.right].map(x => clamp((x - sheet.left) / sheet.width));
        const [top, bottom] = [stage.top, stage.bottom].map(y => clamp((y - sheet.top) / sheet.height));
        return { x: (left + right) / 2, y: (top + bottom) / 2, bottom, width: right - left };
    }

    // A box with this width around a position. It stays on the page if possible.
    boxAround(x, y, width, aspect) {
        const height = width / aspect * this.ratio;
        const left = Math.max(0, Math.min(1 - width, x - width / 2));
        const top = Math.max(0, Math.min(1 - height, y - height / 2));
        return [[left, top], [left + width, top], [left, top + height]];
    }

    zoom(factor, clientX, clientY) {
        const { view, stage } = this;
        const { left, top, width, height } = stage.getBoundingClientRect();
        const next = Math.max(1, Math.min(8, view.scale * factor));
        const [cx, cy] = [clientX - left - width / 2, clientY - top - height / 2];
        view.x = cx - (cx - view.x) * next / view.scale;
        view.y = cy - (cy - view.y) * next / view.scale;
        view.scale = next;
        this.applyView();
    }

    applyView() {
        const { view, stage } = this;
        const limit = size => size * (view.scale - 1) / 2;
        view.x = Math.max(-limit(stage.clientWidth), Math.min(limit(stage.clientWidth), view.x));
        view.y = Math.max(-limit(stage.clientHeight), Math.min(limit(stage.clientHeight), view.y));
        this.sheet.style.transform = "translate(" + view.x + "px, " + view.y + "px) scale(" + view.scale + ")";
        this.sheet.style.setProperty("--zoom", view.scale);
    }

    down(event) {
        this.stage.setPointerCapture(event.pointerId);
        this.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
        if (this.pointers.size > 1) {
            // Two fingers only move the page.
            this.cancelDrag();
            this.drag = { kind: "view", moved: 99 };
            return;
        }
        const start = this.at(event);
        const mark = this.marks[this.selected];
        this.drag = { start, moved: 0, kind: "view" };
        if (mark && (event.target.closest(".grip, .mark") || this.isInside(mark, start))) {
            Object.assign(this.drag, { kind: event.target.closest(".grip") ? "resize" : "move", box: mark.box });
        } else if (this.mode === "draw" || this.mode === "highlight") {
            this.drag.kind = "stroke";
            this.line = [[start[0], start[1] / this.ratio]];
            this.updateLine();
        }
    }

    updateLine() {
        const isHighlight = this.mode === "highlight";
        let line = this.line;
        if (isHighlight) {
            // Lines of text are straight.
            const [first, last] = [line[0], line.at(-1)];
            const y = Math.abs(last[1] - first[1]) < Math.abs(last[0] - first[0]) * 0.35 ? first[1] : last[1];
            line = [first, [last[0], y]];
        }
        this.current = strokesMark([line], isHighlight ? 0.026 : pen.thickness, isHighlight ? pen.highlight : pen.ink,
            this.ratio, isHighlight ? { highlight: true } : {});
        this.draw();
    }

    move(event) {
        const old = this.pointers.get(event.pointerId);
        const { drag } = this;
        if (!old || !drag) {
            return;
        }
        const distance = () => {
            const [a, b] = this.pointers.values();
            return Math.hypot(a.x - b.x, a.y - b.y);
        };
        const before = this.pointers.size === 2 && distance();
        const [dx, dy] = [event.clientX - old.x, event.clientY - old.y];
        drag.moved += Math.abs(dx) + Math.abs(dy);
        drag.x = (drag.x ?? 0) + dx;
        Object.assign(old, { x: event.clientX, y: event.clientY });

        if (drag.kind === "stroke") {
            for (const point of event.getCoalescedEvents?.() ?? [event]) {
                const [x, y] = this.at(point);
                const next = [x, y / this.ratio];
                const last = this.line.at(-1);
                if (Math.hypot(next[0] - last[0], next[1] - last[1]) > 0.003 / this.view.scale) {
                    this.line.push(next);
                }
            }
            this.updateLine();
        } else if (drag.kind === "view") {
            const { view } = this;
            // Both fingers move, but each event is only about one of them.
            view.x += dx / this.pointers.size;
            view.y += dy / this.pointers.size;
            if (before) {
                const [a, b] = this.pointers.values();
                this.zoom(distance() / before, (a.x + b.x) / 2, (a.y + b.y) / 2);
            } else if (view.scale > 1) {
                this.applyView();
            }
        } else if (drag.moved >= 6) {
            if (!drag.isRemembered) {
                this.remember();
                drag.isRemembered = true;
            }
            const [x, y] = this.at(event);
            const mark = { ...this.marks[this.selected] };
            const old = bounds({ box: drag.box });
            if (drag.kind === "resize") {
                const wanted = (old.width + x - drag.start[0]) / old.width;
                const factor = Math.max(0.012 / Math.max(old.width, old.height / this.ratio), Math.min(1.5 / old.width, wanted));
                mark.box = scaleBox(drag.box, factor, old.left, old.top);
            } else {
                // A part of it always stays on the page.
                const [left, top] = [old.left + x - drag.start[0], old.top + y - drag.start[1]];
                const clamp = (value, size) => Math.max(-size / 2, Math.min(1 - size / 2, value));
                mark.box = moveBox(drag.box, clamp(left, old.width) - old.left, clamp(top, old.height) - old.top);
            }
            this.marks[this.selected] = mark;
            this.draw();
        }
    }

    cancelDrag() {
        if (this.drag?.isRemembered) {
            this.undo();
        }
        this.drag = this.current = this.line = null;
        this.draw();
    }

    up(event, isDone) {
        if (!this.pointers.delete(event.pointerId) || this.pointers.size) {
            return;
        }
        const { drag, current } = this;
        const at = this.at(event);
        if (!isDone) {
            return this.cancelDrag();
        }
        this.drag = this.current = this.line = null;
        if (!drag) {
            return;
        }
        if (drag.kind === "stroke") {
            // A highlighter needs a length.
            this.mode === "highlight" && drag.moved < 8 ? this.draw() : this.add(current, false);
        } else if (drag.isRemembered) {
            const mark = this.marks[this.selected];
            const { width } = bounds(mark);
            // The next one probably has the same size.
            if (drag.kind === "resize" && mark.text) {
                pen.textSize = width / mark.outline.width;
            } else if (drag.kind === "resize" && mark.isCheck) {
                pen.checkSize = width;
            }
        } else if (drag.moved < 10 && this.mode === "check") {
            const lines = CHECKS[pen.check].map(line => line.map(([x, y]) =>
                [at[0] + (x - 0.5) * pen.checkSize, at[1] / this.ratio + (y - 0.5) * pen.checkSize]));
            this.add(strokesMark(lines, pen.checkSize * 0.13, pen.ink, this.ratio, { isCheck: true }), false);
        } else if (drag.moved < 10) {
            this.select(this.find(at));
        } else if (drag.kind === "view" && drag.start && this.view.scale === 1 && Math.abs(drag.x) > 80) {
            const next = this.index + (drag.x < 0 ? 1 : -1);
            if (this.screen.pages[next]) {
                this.commit();
                new Annotator(this.screen, next);
            }
        }
    }

    isInside(mark, [x, y]) {
        const { left, top, width, height } = bounds(mark);
        const { width: w, height: h } = this.sheet.getBoundingClientRect();
        return x > left - 12 / w && x < left + width + 12 / w && y > top - 12 / h && y < top + height + 12 / h;
    }

    // The smallest mark is the one that is harder to touch.
    find(position) {
        const size = mark => bounds(mark).width * bounds(mark).height;
        return this.marks.reduce((found, mark, i) => this.isInside(mark, position)
            && (found < 0 || size(mark) <= size(this.marks[found])) ? i : found, -1);
    }

    async addText() {
        this.setMode(null);
        const text = await askText();
        if (text) {
            const { x, y, width } = this.visible;
            const { outline } = text;
            // Long texts must not be wider than the page.
            const size = Math.min(pen.textSize * outline.width, Math.max(0.2, width * 0.94));
            this.add({ ...text, box: this.boxAround(x, y, size, outline.width / outline.height) });
        }
    }

    async changeText() {
        const index = this.selected;
        const old = this.marks[index];
        const text = await askText(old);
        if (text) {
            // The size of the letters stays the same.
            const [x, y] = [text.outline.width / old.outline.width, text.outline.height / old.outline.height];
            const [origin, right, down] = old.box;
            const along = (end, factor) => [origin[0] + (end[0] - origin[0]) * factor, origin[1] + (end[1] - origin[1]) * factor];
            this.remember();
            this.marks[index] = { ...old, ...text, box: [origin, along(right, x), along(down, y)] };
            this.select(index);
        }
    }

    async addSignature(fresh = false) {
        this.setMode(null);
        const signature = !fresh && home.prefs.signature || await drawSignature();
        if (signature) {
            const { x, bottom, width } = this.visible;
            const size = 0.36 * width;
            const height = size / signature.ratio * this.ratio;
            // Signatures are usually at the end.
            this.add({ strokes: signature.strokes, isSignature: true, box: this.boxAround(x + width * 0.2, bottom - 0.06 - height / 2, size, signature.ratio) });
        }
    }

    async changeSignature() {
        const index = this.selected;
        const signature = await drawSignature();
        if (signature) {
            const old = bounds(this.marks[index]);
            this.remember();
            this.marks[index] = {
                strokes: signature.strokes, isSignature: true,
                box: this.boxAround(old.left + old.width / 2, old.top + old.height / 2, old.width, signature.ratio),
            };
            this.select(index);
        }
    }

    async addImage() {
        this.setMode(null);
        let image = null;
        await this.screen.run("Un instant…", async () => image = await call("pdf.image", { id: this.screen.doc }));
        if (image) {
            const { x, y, width } = this.visible;
            const aspect = image.width / image.height;
            this.add({ image: image.image, box: this.boxAround(x, y, 0.4 * width * Math.min(1, aspect), aspect) });
        }
    }

    commit() {
        const { screen, page } = this;
        if (this.history.length) {
            const marks = this.marks.map(mark => toPage(mark, page.turns));
            screen.commit(screen.pages.map(other => other.key === page.key ? { ...page, marks } : other), [page.key]);
        }
    }

    finish() {
        this.commit();
        this.screen.selected = new Set([this.page.key]);
        this.screen.showGrid();
    }
}
