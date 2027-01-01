// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Crops and turns a photo. Only the instructions are sent, see photoedit.go. The
// result is a new file, and the original stays as it is.

"use strict";

const EDITABLE = new Set(["jfif", "jpeg", "jpg", "png", "webp"]);
// Android can read these.
const PHONE_EDITABLE = new Set(["avif", "dng", "heic", "heif", ...EDITABLE]);
const canEdit = item => (home.device.pictures ? PHONE_EDITABLE : EDITABLE).has(extension(item.name)) && !item.missing;

// For photos in landscape format. The other ones are turned.
const RATIOS = { "Libre": null, "Original": 0, "Carré": 1, "4:3": 4 / 3, "3:2": 3 / 2, "16:9": 16 / 9 };
const WHOLE = { x: 0, y: 0, width: 1, height: 1 };
const MIN_CROP = 36;
const CROP_MARGIN = 24;

const limited = (value, min, max) => Math.max(min, Math.min(max, value));

class CropEditor {
    constructor(image, onchange) {
        Object.assign(this, { image, onchange, turns: 0, isMirrored: false, ratioName: "Libre", crop: { ...WHOLE } });
        this.canvas = el("canvas");
        this.frame = el("div.crop-frame", {}, ["nw", "ne", "sw", "se", "n", "s", "w", "e"].map(name => el("i." + name)));
        this.area = el("div.crop-area", {}, this.canvas, this.frame);
        this.element = el("div.stage.crop", {}, this.area);
        this.observer = new ResizeObserver(() => this.place());
        this.observer.observe(this.element);
        this.draw();

        // Otherwise, the browser ignores a button that is touched right after a fast
        // movement.
        this.element.addEventListener("touchstart", event => event.preventDefault(), { passive: false });
        this.element.addEventListener("pointerdown", event => this.down(event));
        this.element.addEventListener("pointermove", event => this.drag?.id === event.pointerId && this.move(event));
        for (const name of ["pointerup", "pointercancel"]) {
            this.element.addEventListener(name, event => {
                if (this.drag?.id === event.pointerId) {
                    this.drag = null;
                    this.frame.classList.remove("moving");
                }
            });
        }
    }

    get hasChanged() {
        const { x, y, width, height } = this.crop;
        return this.turns > 0 || this.isMirrored || x > 0 || y > 0 || width < 1 || height < 1;
    }

    draw() {
        const { image, canvas, turns } = this;
        const [width, height] = turns % 2 ? [image.naturalHeight, image.naturalWidth] : [image.naturalWidth, image.naturalHeight];
        Object.assign(canvas, { width, height });
        const context = canvas.getContext("2d");
        context.translate(width / 2, height / 2);
        this.isMirrored && context.scale(-1, 1);
        context.rotate(turns * Math.PI / 2);
        context.drawImage(image, -image.naturalWidth / 2, -image.naturalHeight / 2);
        this.place();
    }

    place() {
        const { clientWidth, clientHeight } = this.element;
        const { width, height } = this.canvas;
        const scale = Math.min((clientWidth - 2 * CROP_MARGIN) / width, (clientHeight - 2 * CROP_MARGIN) / height);
        if (scale <= 0) {
            return;
        }
        this.size = { width: width * scale, height: height * scale };
        Object.assign(this.area.style, { width: this.size.width + "px", height: this.size.height + "px" });
        const { crop } = this;
        Object.assign(this.frame.style, {
            left: crop.x * 100 + "%", top: crop.y * 100 + "%", width: crop.width * 100 + "%", height: crop.height * 100 + "%",
        });
        this.onchange();
    }

    // In pixels of the screen, which is easier for everything that moves.
    get box() {
        const { crop: { x, y, width, height }, size } = this;
        return { left: x * size.width, top: y * size.height, right: (x + width) * size.width, bottom: (y + height) * size.height };
    }

    set box({ left, top, right, bottom }) {
        const { width, height } = this.size;
        const x = limited(left / width, 0, 1);
        const y = limited(top / height, 0, 1);
        this.crop = { x, y, width: limited(right / width, 0, 1) - x, height: limited(bottom / height, 0, 1) - y };
        this.place();
    }

    get ratio() {
        const value = RATIOS[this.ratioName];
        const { width, height } = this.canvas;
        return value === null ? null : value === 0 ? width / height : width >= height ? value : 1 / value;
    }

    // The largest part with this ratio around the same center.
    setRatio(name) {
        this.ratioName = name;
        this.frame.classList.toggle("fixed", this.ratio !== null);
        if (this.ratio === null) {
            return;
        }
        const { width, height } = this.size;
        const { left, top, right, bottom } = this.box;
        const w = Math.min(width, height * this.ratio);
        const h = w / this.ratio;
        const x = limited((left + right - w) / 2, 0, width - w);
        const y = limited((top + bottom - h) / 2, 0, height - h);
        this.box = { left: x, top: y, right: x + w, bottom: y + h };
    }

    turn(direction) {
        const { x, y, width, height } = this.crop;
        // The photo is turned first and mirrored afterwards.
        this.turns = (this.turns + (this.isMirrored ? -direction : direction) + 4) % 4;
        this.crop = direction > 0 ? { x: 1 - y - height, y: x, width: height, height: width }
            : { x: y, y: 1 - x - width, width: height, height: width };
        this.draw();
    }

    mirror() {
        this.isMirrored = !this.isMirrored;
        this.crop.x = 1 - this.crop.x - this.crop.width;
        this.draw();
    }

    reset() {
        Object.assign(this, { turns: 0, isMirrored: false, crop: { ...WHOLE } });
        this.draw();
    }

    down(event) {
        if (event.button > 0 || this.drag && !event.isPrimary || !this.size) {
            return;
        }
        const { left, top } = this.area.getBoundingClientRect();
        const [px, py] = [event.clientX - left, event.clientY - top];
        const box = this.box;
        // The nearest edges, as long as the finger is close enough. Small frames
        // can still be moved.
        const near = (value, low, high) => {
            const reach = Math.min(28, (high - low) / 3);
            const isLow = Math.abs(value - low) < Math.abs(value - high);
            const edge = isLow ? low : high;
            const isInside = value > low && value < high;
            return Math.abs(value - edge) <= (isInside ? reach : 32) ? isLow ? -1 : 1 : 0;
        };
        const isAround = (value, low, high) => value > low - 32 && value < high + 32;
        if (!isAround(px, box.left, box.right) || !isAround(py, box.top, box.bottom)) {
            return;
        }
        const [sideX, sideY] = [near(px, box.left, box.right), near(py, box.top, box.bottom)];
        // With a fixed ratio, only the corners and the whole frame can be moved.
        const isMove = !sideX && !sideY || this.ratio !== null && !(sideX && sideY);
        this.drag = { id: event.pointerId, x: event.clientX, y: event.clientY, box, sideX: isMove ? 0 : sideX, sideY: isMove ? 0 : sideY };
        this.frame.classList.add("moving");
        this.element.setPointerCapture(event.pointerId);
        event.preventDefault();
    }

    move(event) {
        const { x, y, box, sideX, sideY } = this.drag;
        const { width, height } = this.size;
        let [dx, dy] = [event.clientX - x, event.clientY - y];
        const next = { ...box };
        if (!sideX && !sideY) {
            dx = limited(dx, -box.left, width - box.right);
            dy = limited(dy, -box.top, height - box.bottom);
            this.box = { left: box.left + dx, right: box.right + dx, top: box.top + dy, bottom: box.bottom + dy };
            return;
        }
        // Photos can be very narrow.
        const min = Math.min(MIN_CROP, width, height);
        if (this.ratio === null) {
            sideX < 0 && (next.left = limited(box.left + dx, 0, box.right - min));
            sideX > 0 && (next.right = limited(box.right + dx, box.left + min, width));
            sideY < 0 && (next.top = limited(box.top + dy, 0, box.bottom - min));
            sideY > 0 && (next.bottom = limited(box.bottom + dy, box.top + min, height));
        } else {
            const { ratio } = this;
            const wanted = Math.max(box.right - box.left + dx * sideX, (box.bottom - box.top + dy * sideY) * ratio);
            const space = Math.min(sideX < 0 ? box.right : width - box.left, (sideY < 0 ? box.bottom : height - box.top) * ratio);
            const w = Math.min(space, Math.max(wanted, min, min * ratio));
            sideX < 0 ? next.left = box.right - w : next.right = box.left + w;
            sideY < 0 ? next.top = box.bottom - w / ratio : next.bottom = box.top + w / ratio;
        }
        this.box = next;
    }
}

// Returns the new photo, or nothing if there is none.
async function editPhoto(item) {
    const image = el("img", { alt: "" });
    image.src = "/image?id=" + encodeURIComponent(item.id);
    const screen = new Screen(".edit");
    const { dialog } = screen;
    const leave = async () => {
        if (!editor?.hasChanged || await confirmDialog("Abandonner les modifications ?", "La photo d'origine reste comme elle est.", "Abandonner")) {
            dialog.close();
        }
    };
    let editor = null;
    const save = button("main", "Enregistrer", () => screen.run("Enregistrement de la copie…", async () => {
        const { turns, isMirrored, crop } = editor;
        const created = await call("photo.edit", { id: item.id, turns, mirror: isMirrored, crop });
        const copy = { ...item, ...created, created: undefined, snippet: undefined };
        if (photos && !photos.loading && !photos.items.some(({ id }) => id === copy.id)) {
            photos.items = [...photos.items, copy];
        }
        onPhotos() ? showPhotos() : load(true);
        toast("Copie enregistrée : " + copy.name);
        dialog.close(copy);
    }));
    save.disabled = true;
    screen.fill("Modifier", () => dialog.close(), save, el("div.empty", {}, el("span.spinner")));
    dialog.onclose = () => editor?.observer.disconnect();

    try {
        await image.decode();
    } catch {
        dialog.close();
        toast("Cette photo ne peut pas être affichée, donc pas modifiée non plus.");
        return null;
    }
    if (!dialog.element.isConnected) {
        return null;
    }
    const reset = toolButton("Annuler tout", "undo", () => {
        editor.reset();
        showRatios("Libre");
    });
    editor = new CropEditor(image, () => save.disabled = reset.disabled = !editor?.hasChanged);
    const ratios = el("div.modes", { role: "group", "aria-label": "Format" });
    const showRatios = name => {
        ratios.replaceChildren(...chips(Object.keys(RATIOS), name, chosen => editor.setRatio(chosen)));
        editor.setRatio(name);
    };
    reset.disabled = true;
    screen.fill("Modifier", leave, save, editor.element,
        ratios,
        el("div.buttons", {},
            toolButton("À gauche", "turnback", () => editor.turn(-1)),
            toolButton("À droite", "turn", () => editor.turn(1)),
            toolButton("Miroir", "mirror", () => editor.mirror()),
            reset),
        el("p.soft.small", {}, "Une copie est créée à côté. La photo d'origine n'est pas modifiée."));
    showRatios("Libre");
    return dialog.done;
}
