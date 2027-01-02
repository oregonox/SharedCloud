// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// What was photographed on this day in other years, above all photos.

"use strict";

const MEMORY_DAYS = 3;
const isScreenshot = item => /screen ?_?shot|capture d.écran|screen_?record/i.test(nameOf(item.parent) + "/" + item.name);

let knownMemories = { key: null };

function memories() {
    // Before this, photos may seem to be from the day on which they were copied.
    if (!photos || photos.loading || photos.dating || !photos.dated) {
        // While searching again, the old ones stay where they are.
        const ids = photos?.old && knownMemories.found?.length ? new Set(listing.items.map(item => item.id)) : null;
        return ids ? knownMemories.found.filter(({ items }) => items.every(item => ids.has(item.id))) : [];
    }
    const now = new Date();
    const key = [listing.items, photos, home.favorites, photoFolderKey(), now.toDateString()];
    if (knownMemories.key?.every((part, i) => part === key[i])) {
        return knownMemories.found;
    }

    const { doubles } = photoCopies();
    const isMain = mainPhotos();
    const days = new Map();
    const near = new Map();
    for (const item of listing.items) {
        const time = photoTime(item);
        const date = new Date(time);
        const years = now.getFullYear() - date.getFullYear();
        if (time <= 0 || years < 0 || years > 100 || doubles.has(item.id) || isScreenshot(item) || !isMain(item)) {
            continue;
        }
        // The days around new year belong to the year before or after.
        for (const ago of [years - 1, years, years + 1]) {
            const day = new Date(now.getFullYear() - ago, now.getMonth(), now.getDate());
            const distance = ago > 0 ? Math.abs(Math.round((startOfDay(date) - day) / 86400000)) : Infinity;
            const target = distance === 0 ? days : distance <= MEMORY_DAYS ? near : null;
            target && (target.has(ago) ? target.get(ago).push(item) : target.set(ago, [item]));
        }
    }

    // The same day is better, but a few days don't matter for a nice photo.
    const isExact = days.size > 0;
    const found = [...isExact ? days : near].sort(([a], [b]) => a - b).slice(0, 12).map(([ago, items]) => {
        items.sort((a, b) => photoTime(a) - photoTime(b));
        const usable = items.filter(item => !isVideo(item) && (hasThumbnail(item) || !home.device.pictures && isImage(item)));
        return {
            title: plural(ago, "Il y a 1 an", "Il y a %d ans"),
            details: isExact ? weekFormat.format(photoTime(items[0])) : capitalized(monthFormat.format(photoTime(items[0]))),
            items,
            cover: usable.find(isFavorite) ?? usable[Math.floor(usable.length / 2)] ?? items.find(hasThumbnail) ?? null,
        };
    });
    knownMemories = { key, found, isExact };
    return found;
}

// The same photo may also be visible below, and an image can only be in one place.
const memoryImages = new Map();
const memoryImage = item => ownImage(memoryImages, item, isVideo(item) ? "/photo" : "/cover", 30);

function ownImage(images, item, path, max) {
    const key = pictureURL(path, item);
    let image = images.get(key);
    if (!image) {
        image = el("img", { alt: "", draggable: false });
        image.onerror = () => {
            images.delete(key);
            image.replaceWith(icon(itemIcon(item)));
        };
        images.size > max && images.clear();
        images.set(key, image);
        showPicture(image, item, path);
    }
    return image;
}

function showMemories(isShown) {
    savePrefs({ memories: isShown });
    view.page === "settings" && !searching ? renderSettings() : render();
}

function memoryCards() {
    if (!onPhotos() || view.id || home.prefs.memories === false || isFiltered()) {
        return null;
    }
    const found = memories();
    if (!found.length) {
        return null;
    }
    const hide = iconButton("Masquer les souvenirs", "close", () => {
        showMemories(false);
        toast("Souvenirs masqués. Vous pouvez les retrouver dans Paramètres.", 8000, ["Annuler", () => showMemories(true)]);
    });
    return el("section.memories", { "aria-label": "Souvenirs" },
        el("div.head", {}, el("h2", {}, knownMemories.isExact ? "Ce jour-là" : "Cette semaine-là"), hide),
        el("div.cards", {}, found.map(({ title, details, items, cover }) =>
            el("button.memory", { type: "button", "aria-label": title + ", " + countPhotos(items), onclick: () => preview(items[0], items) },
                el("span.picture", {}, cover ? memoryImage(cover) : icon("image")),
                el("b", {}, title), el("span", {}, details)))));
}
