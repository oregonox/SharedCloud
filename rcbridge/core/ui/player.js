// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Plays a video on top of its picture while it is being loaded, see media.go.

"use strict";

let isMuted = false;

const clockText = time => {
    const seconds = Math.floor(time || 0);
    const parts = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60];
    return (parts[0] ? parts : parts.slice(1)).map((part, i) => i ? String(part).padStart(2, "0") : part).join(":");
};

class Player {
    // onrest tells whether only the video should be visible.
    constructor(slide, { onrest, onfail }) {
        Object.assign(this, { slide, onrest, onfail });
        const { item } = slide;
        this.video = el("video", { playsInline: true, disablePictureInPicture: true, muted: isMuted, "aria-label": item.name });
        this.toggleButton = iconButton("Pause", "pause", () => this.toggle());
        this.soundButton = iconButton("", "sound", () => this.setMuted(!isMuted));
        this.time = el("span");
        this.length = el("span");
        this.slider = el("input", { type: "range", min: 0, max: 1, step: "any", value: 0, "aria-label": "Position", oninput: () => this.seek(Number(this.slider.value)) });
        this.controls = el("div.controls", { onpointerdown: () => this.stir(), onkeydown: () => this.stir() },
            this.toggleButton, this.time, this.slider, this.length, this.soundButton);
        this.spinner = el("span.spinner");

        const on = (names, listener) => names.split(" ").forEach(name => this.video.addEventListener(name, () => this.stopped || listener()));
        on("loadedmetadata", () => {
            // Without this, there would only be the sound.
            this.video.videoWidth ? this.update() : this.fail();
        });
        on("loadeddata", () => slide.element.classList.add("playing"));
        on("timeupdate durationchange", () => this.update());
        on("play pause", () => {
            this.update();
            this.stir();
        });
        on("waiting seeking", () => this.wait(true));
        on("playing seeked canplay", () => this.wait(false));
        on("seeked", () => this.seekNext());
        on("ended", () => this.stop());
        on("error", () => this.fail());

        slide.element.classList.add("opened");
        slide.picture.append(this.video);
        slide.element.append(this.controls);
        this.update();
        this.setMuted(isMuted);
        this.wait(true);
        this.video.src = "/media?id=" + encodeURIComponent(item.id) + "&size=" + item.size;
        this.play();
        this.toggleButton.focus({ preventScroll: true, focusVisible: false });
    }

    play() {
        // Failures also have an event.
        this.video.play().catch(() => {});
    }

    toggle() {
        this.video.paused ? this.play() : this.video.pause();
    }

    setMuted(value) {
        this.video.muted = isMuted = value;
        this.soundButton.replaceChildren(icon(value ? "muted" : "sound"));
        this.soundButton.title = this.soundButton.ariaLabel = value ? "Remettre le son" : "Couper le son";
    }

    // Every position needs something else from the cloud, so only the last one is
    // used if the finger is faster.
    seek(time) {
        this.wanted = time;
        this.video.seeking || this.seekNext();
        this.update();
    }

    seekNext() {
        if (this.wanted !== null && this.wanted !== undefined) {
            this.video.currentTime = this.wanted;
            this.wanted = null;
        }
    }

    update() {
        const { paused, duration, currentTime } = this.video;
        const isKnown = Number.isFinite(duration) && duration > 0;
        const time = this.wanted ?? currentTime;
        this.slider.max = isKnown ? duration : 1;
        this.slider.value = isKnown ? time : 0;
        this.slider.disabled = !isKnown;
        this.slider.setAttribute("aria-valuetext", clockText(time));
        this.time.textContent = clockText(time);
        this.length.textContent = isKnown ? clockText(duration) : "";
        const label = paused ? "Lire" : "Pause";
        if (this.toggleButton.title !== label || !this.isLabelled) {
            this.isLabelled = true;
            this.toggleButton.title = this.toggleButton.ariaLabel = label;
            this.toggleButton.replaceChildren(icon(paused ? "play" : "pause"));
        }
    }

    wait(isWaiting) {
        clearTimeout(this.waitTimer);
        isWaiting || this.spinner.remove();
        if (isWaiting) {
            this.waitTimer = setTimeout(() => this.slide.element.append(this.spinner), 400);
        }
    }

    // The bars disappear if nobody needs them.
    stir() {
        clearTimeout(this.restTimer);
        this.onrest(false);
        this.restTimer = setTimeout(() => this.video.paused || this.stopped || this.onrest(true), 3000);
    }

    fail() {
        const hadStarted = this.video.currentTime > 0;
        this.stop();
        this.onfail(this.slide.item, hadStarted);
    }

    stop() {
        if (this.stopped) {
            return;
        }
        this.stopped = true;
        clearTimeout(this.restTimer);
        clearTimeout(this.waitTimer);
        this.video.pause();
        // This also stops loading it.
        this.video.removeAttribute("src");
        this.video.load();
        const hadFocus = this.controls.contains(document.activeElement);
        [this.video, this.controls, this.spinner].forEach(element => element.remove());
        this.slide.element.classList.remove("opened", "playing");
        this.slide.player = null;
        hadFocus && this.slide.playButton?.focus({ preventScroll: true, focusVisible: false });
        this.onrest(false);
    }
}
