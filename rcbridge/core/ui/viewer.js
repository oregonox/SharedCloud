// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Shows photos in the whole window. The next ones are already there while swiping,
// and there is always something to see: first the picture of the list, then the
// real photo.

"use strict";

const isShowable = item => isImage(item) || isVideo(item);

// What the list has already loaded. Copying it takes no time, unlike asking for it
// again.
function loadedPicture(item) {
    for (const path of ["/cover", "/photo", "/thumbnail"]) {
        const image = thumbnails.get(path + "?" + item.id + "?" + item.modified);
        if (image?.complete && image.naturalWidth) {
            const canvas = el("canvas", { width: image.naturalWidth, height: image.naturalHeight });
            canvas.getContext("2d").drawImage(image, 0, 0);
            return canvas;
        }
    }
    return null;
}

// One photo with everything that belongs to it.
class Slide {
    constructor(item, play) {
        this.item = item;
        this.early = loadedPicture(item);
        this.picture = el("div.picture", {}, this.early ?? el("span.no-picture", {}, icon(isVideo(item) ? "video" : "image")));
        this.playButton = isVideo(item) ? el("button.main.play",
            { type: "button", "aria-label": "Lire la vidéo", title: "Lire la vidéo", onclick: () => play(this) }, icon("play")) : null;
        this.element = el("div.slide", {}, this.picture, this.playButton);
        this.player = null;
        this.loading = null;
        this.images = [];
    }

    // The picture is only replaced when the new one can be shown at once.
    load() {
        return this.loading ??= (async () => {
            if (isVideo(this.item)) {
                !this.early && hasThumbnail(this.item) && await this.show("/photo");
                return;
            }
            const spinner = el("span.spinner");
            const timer = setTimeout(() => this.element.append(spinner), 400);
            // The large one can take much longer for clouds.
            const early = !this.early && hasThumbnail(this.item) ? this.show("/photo") : null;
            const isShown = await this.show("/image");
            clearTimeout(timer);
            spinner.remove();
            if (!isShown && !await early && !this.early && !this.removed) {
                this.picture.replaceChildren(el("div.empty", {}, "Cette image ne peut pas être affichée ici."));
            }
        })();
    }

    async show(path) {
        const image = el("img", { alt: this.item.name, draggable: false });
        this.images.push(image);
        image.src = path + "?id=" + encodeURIComponent(this.item.id);
        try {
            await image.decode();
        } catch {
            return false;
        }
        if (path === "/image" || !this.isComplete) {
            this.isComplete = path === "/image";
            this.picture.firstChild.replaceWith(image);
        }
        return true;
    }

    remove() {
        this.removed = true;
        this.player?.stop();
        this.element.remove();
        // Stop loading what nobody will see.
        this.images.forEach(image => image.complete || image.removeAttribute("src"));
    }
}

const SLIDE_GAP = 24;

// Swipe between photos, zoom with two fingers or by tapping twice, pull down to
// close.
class Gallery {
    constructor(images, { play, onchange, ontap, onpull, onclose }) {
        Object.assign(this, { images, play, onchange, ontap, onpull, onclose });
        this.slides = new Map();
        this.pointers = new Map();
        this.index = 0;
        this.shift = this.pull = 0;
        this.element = el("div.stage.slides", {});
        this.reset();

        const on = (type, listener) => this.element.addEventListener(type, listener);
        // Otherwise, the browser ignores a button that is touched right after swiping.
        this.element.addEventListener("touchstart", event => event.target.closest("button, .controls") || event.preventDefault(), { passive: false });
        on("pointerdown", event => this.down(event));
        on("pointermove", event => this.move(event));
        on("pointerup", event => this.up(event));
        on("pointercancel", event => this.up(event));
        on("wheel", event => {
            event.preventDefault();
            this.zoom(event.deltaY < 0 ? 1.2 : 1 / 1.2, event.clientX, event.clientY);
        });
        this.observer = new ResizeObserver(() => {
            this.reset();
            this.place(false);
        });
        this.observer.observe(this.element);
    }

    get current() {
        return this.images[this.index];
    }

    get slide() {
        return this.slides.get(this.current?.id);
    }

    reset() {
        [this.scale, this.x, this.y] = [1, 0, 0];
    }

    // Show another photo. It slides in if it is next to the old one.
    show(index, animated = false) {
        // The old photo goes back to its normal size while it leaves.
        this.slide && (this.slide.picture.style.transform = "");
        this.slide?.player?.stop();
        this.index = index;
        this.reset();
        this.shift = this.pull = 0;

        // These stay, so that swiping back and forth is fast too.
        const wanted = new Set();
        for (const offset of [0, 1, -1, 2, -2]) {
            const item = this.images[index + offset];
            if (!item) {
                continue;
            }
            if (Math.abs(offset) < 2 && !this.slides.has(item.id)) {
                const slide = new Slide(item, this.play);
                this.slides.set(item.id, slide);
                this.element.append(slide.element);
                this.put(slide, offset, false);
            }
            wanted.add(item.id);
        }
        for (const [id, slide] of this.slides) {
            if (!wanted.has(id)) {
                slide.remove();
                this.slides.delete(id);
            }
        }
        this.place(animated);
        this.onchange(this.current);
        this.preload();
    }

    async preload() {
        const { index } = this;
        await this.slide.load();
        for (const offset of [1, -1]) {
            if (index === this.index && this.images[index + offset]) {
                await this.slides.get(this.images[index + offset].id)?.load();
            }
        }
    }

    step(offset, animated = true) {
        const isPossible = !!this.images[this.index + offset];
        isPossible && this.show(this.index + offset, animated);
        return isPossible;
    }

    // Show something that was created from the current one.
    add(item) {
        this.images.splice(this.index + 1, 0, item);
        this.step(1);
    }

    // Show what comes next after this one is gone.
    leave(item) {
        const index = this.images.findIndex(other => other.id === item.id);
        if (index < 0) {
            return true;
        }
        this.images.splice(index, 1);
        this.slides.get(item.id)?.remove();
        this.slides.delete(item.id);
        this.images.length && this.show(Math.min(index, this.images.length - 1));
        return this.images.length > 0;
    }

    put(slide, offset, animated) {
        const { style } = slide.element;
        slide.element.classList.toggle("moving", animated);
        slide.element.inert = offset !== 0;
        style.visibility = Math.abs(offset) < 2 ? "" : "hidden";
        style.transform = "translateX(" + (offset * (this.element.clientWidth + SLIDE_GAP) + this.shift) + "px)";
    }

    place(animated) {
        this.images.slice(Math.max(0, this.index - 2), this.index + 3).forEach((item, i) => {
            const slide = this.slides.get(item.id);
            slide && this.put(slide, Math.max(0, this.index - 2) + i - this.index, animated);
        });
        this.placePicture(animated);
    }

    placePicture(animated = false) {
        const { picture } = this.slide;
        const amount = Math.min(1, this.pull / this.element.clientHeight);
        picture.classList.toggle("moving", animated);
        picture.style.transform = this.pull ? "translateY(" + this.pull + "px) scale(" + (1 - amount / 2) + ")"
            : this.scale > 1 ? "translate(" + this.x + "px, " + this.y + "px) scale(" + this.scale + ")" : "";
        this.onpull(this.pull > 0);
    }

    // The edges of the photo can't be moved into the window.
    limit() {
        const picture = this.slide.picture.firstChild;
        const [width, height] = [picture.naturalWidth || picture.width || 1, picture.naturalHeight || picture.height || 1];
        const { clientWidth, clientHeight } = this.element;
        const fit = Math.min(clientWidth / width, clientHeight / height) * this.scale;
        const range = (size, space) => Math.max(0, (size * fit - space) / 2);
        const [maxX, maxY] = [range(width, clientWidth), range(height, clientHeight)];
        this.x = Math.max(-maxX, Math.min(maxX, this.x));
        this.y = Math.max(-maxY, Math.min(maxY, this.y));
    }

    // The point below the fingers stays where it is.
    zoom(factor, centerX, centerY, animated = false) {
        if (isVideo(this.current)) {
            return;
        }
        const { left, top, width, height } = this.element.getBoundingClientRect();
        const next = Math.max(1, Math.min(8, this.scale * factor));
        const [cx, cy] = [centerX - left - width / 2, centerY - top - height / 2];
        this.x = cx - (cx - this.x) * next / this.scale;
        this.y = cy - (cy - this.y) * next / this.scale;
        this.scale = next;
        next === 1 ? this.reset() : this.limit();
        this.placePicture(animated);
    }

    down(event) {
        if (event.button > 0 || event.target.closest(".controls")) {
            return;
        }
        if (!this.pointers.size) {
            // Another swipe can start before the last one has ended.
            const { transform } = getComputedStyle(this.slide.element);
            this.shift = transform === "none" ? 0 : new DOMMatrix(transform).m41;
            this.shift && this.place(false);
            this.start = { x: event.clientX, y: event.clientY, shift: this.shift, button: !!event.target.closest("button") };
            this.kind = this.shift ? "swipe" : null;
            this.last = [];
        } else {
            this.kind = "zoom";
            this.shift = this.pull = 0;
            this.place(false);
        }
        this.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
        this.kind && this.element.setPointerCapture(event.pointerId);
    }

    move(event) {
        const old = this.pointers.get(event.pointerId);
        if (!old) {
            return;
        }
        const before = [...this.pointers.values()].map(({ x, y }) => ({ x, y }));
        const [dx, dy] = [event.clientX - old.x, event.clientY - old.y];
        Object.assign(old, { x: event.clientX, y: event.clientY });
        if (this.pointers.size === 2) {
            const distance = ([a, b]) => Math.hypot(a.x - b.x, a.y - b.y);
            const [a, b] = this.pointers.values();
            return distance(before) && this.zoom(distance([a, b]) / distance(before), (a.x + b.x) / 2, (a.y + b.y) / 2);
        }
        if (this.pointers.size > 2) {
            return;
        }

        const [x, y] = [event.clientX - this.start.x, event.clientY - this.start.y];
        if (!this.kind) {
            if (Math.hypot(x, y) < 8) {
                return;
            }
            this.kind = this.scale > 1 ? "zoom" : Math.abs(x) >= Math.abs(y) ? "swipe" : "pull";
            // Before this, it could have been a click on a button.
            this.element.setPointerCapture(event.pointerId);
        }
        this.last = [...this.last.filter(({ time }) => event.timeStamp - time < 100), { x: event.clientX, y: event.clientY, time: event.timeStamp }];
        if (this.kind === "swipe") {
            const isEnd = !this.images[this.index + (x + this.start.shift < 0 ? 1 : -1)];
            this.shift = (x + this.start.shift) * (isEnd ? .3 : 1);
            this.place(false);
        } else if (this.kind === "pull") {
            this.pull = Math.max(0, y);
            this.placePicture();
        } else if (this.scale > 1) {
            this.x += dx;
            this.y += dy;
            this.limit();
            this.placePicture();
        }
    }

    // In pixels per millisecond, unless the finger stayed where it was.
    speed(axis, now) {
        const [first, last] = [this.last[0], this.last.at(-1)];
        return first && last.time > first.time && now - last.time < 80 ? (last[axis] - first[axis]) / (last.time - first.time) : 0;
    }

    up(event) {
        if (!this.pointers.delete(event.pointerId) || this.pointers.size) {
            // The finger that is left doesn't continue from the old place.
            return;
        }
        const isCancelled = event.type === "pointercancel";
        const { kind, shift, pull } = this;
        if (!kind) {
            return isCancelled || this.start.button || this.tap(event);
        }
        if (kind === "swipe") {
            const speed = this.speed("x", event.timeStamp);
            // Going on while the last photo is still sliding in also counts.
            const isFast = Math.abs(speed) > .3;
            const direction = Math.sign(isFast ? speed : shift);
            const isEnough = isFast ? direction === Math.sign(shift) || direction === -Math.sign(this.start.shift)
                : Math.abs(shift) > this.element.clientWidth / 3;
            if (isCancelled || !isEnough || !this.step(-direction)) {
                this.shift = 0;
                this.place(true);
            }
        } else if (kind === "pull") {
            if (!isCancelled && (pull > this.element.clientHeight / 6 || pull > 20 && this.speed("y", event.timeStamp) > .5)) {
                return this.onclose();
            }
            this.pull = 0;
            this.placePicture(true);
        }
    }

    tap(event) {
        const now = event.timeStamp;
        clearTimeout(this.tapTimer);
        if (isVideo(this.current)) {
            // There is nothing to zoom, so there is no need to wait.
            return event.pointerType === "mouse" ? this.slide.player ? this.slide.player.toggle() : this.play(this.slide) : this.ontap();
        }
        if (now - (this.lastTap ?? -1000) < 300) {
            this.lastTap = null;
            return this.zoom(this.scale > 1 ? 1 / this.scale : 2.5, event.clientX, event.clientY, true);
        }
        this.lastTap = now;
        if (event.pointerType !== "mouse") {
            this.tapTimer = setTimeout(() => this.ontap(), 300);
        }
    }

    close() {
        clearTimeout(this.tapTimer);
        this.observer.disconnect();
        this.slides.forEach(slide => slide.remove());
    }
}

function viewerHeader(item, dialog) {
    const openWith = () => {
        dialog.close();
        openItem(item, { choose: onPhone() });
    };
    const time = onPhotos() ? photoTime(item) : item.modified;
    return el("header", {},
        iconButton("Fermer", compact.matches ? "back" : "close", () => dialog.close()),
        el("h1", {}, el("span", {}, item.name), el("span.soft", {}, [time > 0 && timeFormat.format(time), formatSize(item.size), placeOf(item.id)?.name].filter(Boolean).join(" · "))),
        !isTrash() && (compact.matches ? iconButton("Ouvrir avec…", "open", openWith) : button("text", "Ouvrir avec…", openWith, "open")));
}

// Shows a file, and other photos next to it: the ones of the list, or the given
// ones.
function preview(first, selected = null) {
    if (first.missing) {
        return openItem(first);
    }
    const isDocument = !isShowable(first);
    const dialog = new Dialog(".viewer" + (isDocument ? "" : ".photo"));
    const fromTrash = isTrash();
    let [header, bar] = [el("header"), el("footer")];

    // Show the next one after this one is gone.
    const leave = item => isDocument || !gallery.leave(item) ? dialog.close() : null;
    const actions = item => [
        fromTrash && ["Restaurer", "undo", async () => await restoreTrash([item]) && leave(item)],
        fromTrash && ["Supprimer", "delete", async () => await emptyTrash([item]) && leave(item)],
        !fromTrash && onPhone() && ["Partager", "share", () => shareItems([item])],
        !fromTrash && ["Favori", "star", async () => {
            await setFavorites([item], !isFavorite(item));
            (isDocument || gallery.current === item) && showBars(item);
        }, isFavorite(item)],
        !fromTrash && onPhotos() && ["Album", "album", () => addToAlbum([item])],
        !fromTrash && canEdit(item) && ["Modifier", "crop", async () => {
            const created = await editPhoto(item);
            created && dialog.element.isConnected && gallery.add(created);
        }],
        !fromTrash && ["Supprimer", "delete", async () => await deleteItems([item]) && leave(item)],
    ].filter(Boolean);
    const showBars = item => {
        const old = [header, bar];
        header = viewerHeader(item, dialog);
        bar = el("footer", {}, actions(item).map(([label, iconName, action, pressed]) =>
            el("button.tab" + (pressed ? ".marked" : ""), { type: "button", onclick: action, "aria-pressed": pressed === undefined ? undefined : String(pressed) },
                icon(iconName), el("span", {}, label))));
        old[0].replaceWith(header);
        old[1].replaceWith(bar);
    };

    let gallery = null;
    let content = el("div.empty", {}, "Chargement…");
    dialog.element.addEventListener("keydown", event => {
        if (event.target.closest("dialog") !== dialog.element) {
            return;
        }
        if (event.target.type === "range") {
            return;
        }
        if (event.key === " " && gallery && isVideo(gallery.current) && !event.target.closest("button")) {
            event.preventDefault();
            gallery.slide.player ? gallery.slide.player.toggle() : play(gallery.slide);
        }
        const offset = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
        offset && gallery?.step(offset);
        event.key === "Delete" && actions(gallery?.current ?? first).at(-1)[2]();
    });

    if (isDocument) {
        dialog.element.append(header, content, bar);
        showBars(first);
        const fill = element => dialog.element.isConnected && content.replaceWith(element);
        call("text", { id: first.id }).then(({ text }) => fill(el("pre", {}, text)), error => fill(el("div.empty", {}, error.message)));
        return;
    }

    const images = selected ? [...selected] : shown.filter(isShowable);
    const setBare = isBare => dialog.element.classList.toggle("bare", isBare);
    const play = slide => {
        slide.player ??= new Player(slide, {
            onrest: setBare,
            onfail: (item, hadStarted) => hadStarted ? toast("La lecture s'est arrêtée. Vérifiez votre connexion.")
                : toast("Cette vidéo ne peut pas être lue ici.", 8000, fromTrash ? null : ["Autre appli", () => openItem(item, { choose: onPhone() })]),
        });
    };
    const arrows = [["Précédente", -1], ["Suivante", 1]].map(([label, offset]) => {
        const arrow = iconButton(label, "chevron", () => gallery.step(offset));
        arrow.classList.add("arrow", offset < 0 ? "left" : "right");
        return arrow;
    });
    gallery = new Gallery(images, {
        play,
        onchange: item => {
            showBars(item);
            arrows[0].hidden = item === images[0];
            arrows[1].hidden = item === images.at(-1);
        },
        ontap: () => {
            const { player } = gallery.slide;
            const isBare = dialog.element.classList.contains("bare");
            player && isBare ? player.stir() : (player || compact.matches) && setBare(!isBare);
        },
        onpull: isPulled => dialog.element.classList.toggle("pulled", isPulled),
        onclose: () => dialog.close(),
    });
    content = el("div.photos-area", {}, gallery.element, arrows);
    dialog.element.append(header, content, bar);
    dialog.onclose = () => {
        document.removeEventListener("visibilitychange", hide);
        const { current } = gallery;
        gallery.close();
        current && !selected && showRow(shown.findIndex(item => item.id === current.id));
    };
    // Nobody wants to hear a video that isn't visible.
    const hide = () => document.hidden && gallery.slide?.player?.video.pause();
    document.addEventListener("visibilitychange", hide);
    gallery.element.addEventListener("pointermove", event => event.pointerType === "mouse" && gallery.slide.player?.stir());
    gallery.show(Math.max(0, images.findIndex(item => item.id === first.id)));
    isVideo(first) && play(gallery.slide);
}
