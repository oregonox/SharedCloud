// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// All photos and videos of the device and of all clouds: looking for them, putting them in
// order, and only showing some of them.

"use strict";

// Looking for all photos takes a while, so the result is kept:
// { items, failures, loading, time }.
let photos = null;
const PHOTOS_VALID = 10 * 60 * 1000;

async function loadPhotos(own, forget) {
    showPhotos();
    loadAlbums();
    if (photos && !forget && !photos.loading && Date.now() - photos.time < PHOTOS_VALID) {
        return readDates();
    }
    // The old ones stay visible in the meantime.
    photos = { items: photos?.items ?? [], old: !!photos?.items.length, failures: [], loading: true, time: 0 };
    showPhotos();
    try {
        await call("search.start", { places: searchPlaces() });
        if (own === generation) {
            findPhotos();
        }
    } catch (error) {
        photos = { ...photos, failures: [{ message: error.message }], loading: false };
        own === generation && showPhotos();
    }
}

let photosTimer = 0;

async function findPhotos() {
    const own = photos;
    clearTimeout(photosTimer);
    const types = [...(home.device.pictures ? PHONE_IMAGES : IMAGES), ...VIDEOS];
    const result = await call("search.photos", { types, hidden: !!home.prefs.hidden }).catch(() => null);
    if (!result || own !== photos || !own.loading || !onPhotos()) {
        return;
    }
    const { items, failures } = withPlaces(result);
    const isNew = !result.loading || !own.old && items.length !== own.items.length || failures.length !== own.failures.length;
    if (!result.loading || !own.old) {
        own.items = items;
    }
    own.omitted = result.total - result.items.length;
    Object.assign(own, { failures, loading: result.loading, time: result.loading ? 0 : Date.now() });
    if (isNew) {
        showPhotos();
    }
    if (result.loading) {
        photosTimer = setTimeout(findPhotos, 2000);
    } else {
        call("search.stop").catch(() => {});
        readDates();
    }
}

// When a photo was taken is in the file. Reading all of them takes long, so this
// happens after everything is visible, starting with the newest ones.
const photoTime = item => item.taken > 0 ? item.taken : item.modified;
const DATED = new Set(["3gp", "avif", "dng", "heic", "heif", "jfif", "jpeg", "jpg", "m4v", "mov", "mp4", "png", "webp"]);
const MAX_CLOUD_DATES = 1000;

async function readDates() {
    const own = photos;
    if (own.dating || own.dated) {
        return;
    }
    own.dating = true;
    const { doubles } = photoCopies();
    const unknown = own.items.filter(item => !item.taken && DATED.has(extension(item.name))).sort((a, b) => b.modified - a.modified);
    const isCurrent = () => own === photos && onPhotos() && !own.loading;
    const byId = new Map(unknown.map(item => [item.id, item]));

    // Returns whether it makes sense to go on.
    let isNew = false;
    const read = async items => {
        const result = await call("photos.dates", { items: items.map(({ id, name, size, modified }) => ({ id, name, size, modified })) }).catch(() => null);
        for (const [id, taken] of Object.entries(result?.dates ?? {})) {
            const item = byId.get(id);
            item.taken = taken;
            isNew ||= taken > 0 && Math.abs(taken - item.modified) > 1000;
        }
        return !!result && !result.stopped;
    };
    const show = () => {
        if (isNew && isCurrent()) {
            isNew = false;
            arranged.key = null;
            render();
        }
    };
    const readAll = async (items, size, pause) => {
        for (let i = 0; i < items.length; i += size) {
            if (!await read(items.slice(i, i + size)) || !isCurrent()) {
                break;
            }
            // Photos moving around all the time would be annoying.
            (i / size) % 10 === 9 && show();
            await new Promise(resolve => setTimeout(resolve, pause));
        }
        show();
    };
    await readAll(unknown.filter(isDevicePhoto), 200, 0);
    if (isCurrent()) {
        // Too many requests would block other things. The next ones follow when
        // the photos are searched again.
        await readAll(unknown.filter(item => !isDevicePhoto(item) && !doubles.has(item.id)).slice(0, MAX_CLOUD_DATES), 20, 200);
    }
    own.dating = false;
    own.dated = isCurrent();
    unknown.length && call("photos.dated").catch(() => {});
}

function showPhotos() {
    listing = { items: photos?.items ?? [], failures: photos?.failures ?? [], loading: photos?.loading ?? true, places: new Set() };
    const ids = new Set(listing.items.map(item => item.id));
    selection = new Set([...selection].filter(id => ids.has(id)));
    render();
    freeDialog?.update();
    if (restoreScroll && !listing.loading) {
        $("content").scrollTop = restoreScroll;
        restoreScroll = 0;
    }
}

// Order and filters.

const PERIODS = {
    day: ["Par jour", "Jour"],
    week: ["Par semaine", "Semaine"],
    month: ["Par mois", "Mois"],
    year: ["Par année", "Année"],
    none: ["Sans dates", "Sans dates"],
};
const photoView = () => ({ period: "month", byFolder: false, oldest: false, ...home.prefs.photos });

// These are not stored. Otherwise, photos would seem to be missing later.
const NO_FILTER = { saved: null, where: null, folder: null, favorites: false, kind: null, album: null };
let photoFilter = NO_FILTER;
const isFiltered = () => Object.keys(NO_FILTER).some(key => photoFilter[key] !== NO_FILTER[key]);

const KINDS = {
    photo: ["Photos", "image", item => !isVideo(item)],
    video: ["Vidéos", "video", isVideo],
};

function countPhotos(items) {
    const videos = items.filter(isVideo).length;
    return videos === items.length && videos ? plural(videos, "%d vidéo", "%d vidéos")
        : videos ? plural(items.length, "", "%d photos et vidéos") : plural(items.length, "%d photo", "%d photos");
}

const isDevicePhoto = item => isLocal(item.id);
const photoPlaces = () => ({
    device: [onPhone() ? "Ce téléphone" : "Ce PC", onPhone() ? "phone" : "desktop", isDevicePhoto],
    cloud: ["Clouds", "cloud", item => item.place.kind === "cloud"],
    vault: ["Dossiers chiffrés", "lock", item => ["vault", "common"].includes(item.place.kind)],
});

// Finds the copies of the photos of this device in the clouds. Only what is there
// now counts, and not what was copied once: users may delete their photos because
// of this.
let knownCopies = { items: null };

// Files of these types practically never have the same size by accident.
const COMPRESSED = new Set([...VIDEOS, "avif", "gif", "heic", "heif", "jfif", "jpeg", "jpg", "png", "webp"]);

// Copies get a number if there is already another photo with the same name.
const originalName = item => item.name.toLowerCase().replace(/ \(\d+\)(?=\.[^.]*$)/, "");

const isSamePhoto = (a, b) => a.size === b.size && originalName(a) === originalName(b)
    && (Math.abs(a.modified - b.modified) < 2000
        // Not every app keeps the time when copying something to a cloud.
        || a.name.toLowerCase() === b.name.toLowerCase() && COMPRESSED.has(extension(a.name)));

function photoCopies() {
    const items = listing.items;
    if (knownCopies.items !== items) {
        const bySize = new Map();
        for (const item of items) {
            if (!isDevicePhoto(item) && item.size > 0) {
                bySize.has(item.size) ? bySize.get(item.size).push(item) : bySize.set(item.size, [item]);
            }
        }
        const copies = new Map();
        const doubles = new Set();
        for (const item of items) {
            const same = isDevicePhoto(item) ? (bySize.get(item.size) ?? []).filter(other => isSamePhoto(item, other)) : [];
            if (same.length) {
                copies.set(item.id, same);
                same.forEach(other => doubles.add(other.id));
            }
        }
        knownCopies = { items, copies, doubles };
    }
    return knownCopies;
}

// The other files with the same photos, for deleting them everywhere. Two equal
// photos on this device are not copies of each other.
function otherCopies(items) {
    const ids = new Set(items.map(item => item.id));
    const bySize = new Map();
    for (const item of items) {
        bySize.has(item.size) ? bySize.get(item.size).push(item) : bySize.set(item.size, [item]);
    }
    return listing.items.filter(other => other.size > 0 && !ids.has(other.id) && bySize.get(other.size)?.some(item =>
        !(isDevicePhoto(item) && isDevicePhoto(other)) && isSamePhoto(item, other)));
}

// For example "sur ce téléphone, dans Google Drive et dans kDrive".
function whereText(items) {
    const places = new Set(items.filter(item => !isDevicePhoto(item))
        .map(item => item.place.kind === "common" ? "dans le dossier commun" : "dans " + (item.place.name ?? "un cloud")));
    const names = [items.some(isDevicePhoto) && "sur " + thisDevice(), ...places].filter(Boolean);
    return names.length > 1 ? names.slice(0, -1).join(", ") + " et " + names.at(-1) : names[0];
}

const isSaved = item => !isDevicePhoto(item) || photoCopies().copies.has(item.id);
// While the clouds are still being searched, copies may be missing.
const knowsSaved = () => !photos?.loading || photos.old;
const hasClouds = () => home.places.some(place => place.kind === "cloud");

const unsavedBadge = item => onPhotos() && home.backup?.enabled && knowsSaved() && !isSaved(item)
    && el("span.unsaved", { title: "Pas encore sauvegardée" }, icon("cloud-off"));

const startOfDay = date => new Date(date.getFullYear(), date.getMonth(), date.getDate());

function periodStart(time, period) {
    const date = new Date(time);
    switch (period) {
        case "day": return startOfDay(date).getTime();
        // Weeks start on Monday.
        case "week": return new Date(date.getFullYear(), date.getMonth(), date.getDate() - (date.getDay() + 6) % 7).getTime();
        case "month": return new Date(date.getFullYear(), date.getMonth(), 1).getTime();
        case "year": return new Date(date.getFullYear(), 0, 1).getTime();
        default: return 0;
    }
}

const dayFormat = new Intl.DateTimeFormat("fr", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
const weekFormat = new Intl.DateTimeFormat("fr", { day: "numeric", month: "short", year: "numeric" });
const monthFormat = new Intl.DateTimeFormat("fr", { month: "long", year: "numeric" });
const capitalized = text => text[0].toUpperCase() + text.slice(1);

function periodName(start, period) {
    const date = new Date(start);
    if (start < 0) {
        return "Date inconnue";
    }
    switch (period) {
        case "day": {
            const days = Math.round((startOfDay(new Date()) - date) / 86400000);
            return days === 0 ? "Aujourd'hui" : days === 1 ? "Hier" : capitalized(dayFormat.format(date));
        }
        case "week": return start === periodStart(Date.now(), "week") ? "Cette semaine"
            : weekFormat.formatRange(date, new Date(date.getFullYear(), date.getMonth(), date.getDate() + 6));
        case "month": return capitalized(monthFormat.format(date));
        default: return String(date.getFullYear());
    }
}

// The photos in the order in which they are shown, and the headings by the index
// of the photo that comes after them.
let arranged = { key: null };

function arrangedPhotos() {
    const view = photoView();
    const key = [listing.items, home.favorites, photos?.loading, JSON.stringify([view, photoFilter, home.places.length]), currentAlbum()];
    if (arranged.key?.every((part, i) => part === key[i])) {
        return arranged;
    }

    const { doubles } = photoCopies();
    const { saved, where, folder, favorites, kind } = photoFilter;
    const isThere = where && photoPlaces()[where][2];
    const inAlbum = currentAlbum() && albumIds(currentAlbum());
    const items = saved !== null && !knowsSaved() ? [] : listing.items.filter(item =>
        (saved === null || isSaved(item) === saved)
        && (!isThere || isThere(item))
        && (!folder || item.parent === folder)
        && (!favorites || isFavorite(item))
        && (!kind || KINDS[kind][2](item))
        && (!inAlbum || inAlbum.has(item.id))
        // The same photo is only shown once.
        && (isThere || folder || favorites || !doubles.has(item.id)));

    const starts = new Map(items.map(item => [item, photoTime(item) > 0 ? periodStart(photoTime(item), view.period) : view.period === "none" ? 0 : -1]));
    const direction = view.oldest ? 1 : -1;
    const names = new Map();
    const folderOf = item => names.get(item.parent) ?? names.set(item.parent, pathText(item.parent)).get(item.parent);
    items.sort((a, b) => direction * (starts.get(a) - starts.get(b))
        || (view.byFolder ? collator.compare(folderOf(a), folderOf(b)) : 0)
        || direction * (photoTime(a) - photoTime(b)));

    const headings = new Map();
    let period = null;
    let group = null;
    items.forEach((item, index) => {
        const isNew = !index || starts.get(item) !== starts.get(items[index - 1]);
        const isNewFolder = view.byFolder && (isNew || item.parent !== items[index - 1].parent);
        if (isNew && view.period !== "none") {
            period = { text: periodName(starts.get(item), view.period), start: index, count: 0 };
            headings.set(index, [period]);
        }
        if (isNewFolder) {
            group = { text: folderOf(item), start: index, count: 0, isFolder: true };
            headings.set(index, [...headings.get(index) ?? [], group]);
        }
        period && period.count++;
        group && group.count++;
    });
    return arranged = { key, items, headings };
}

const headingItems = ({ start, count }) => shown.slice(start, start + count);

function photoHeadings(index) {
    return (arrangedPhotos().headings.get(index) ?? []).map(heading => {
        const select = iconButton("Sélectionner ce groupe", "check", () => {
            const items = headingItems(heading);
            const all = items.every(item => selection.has(item.id));
            items.forEach(item => all ? selection.delete(item.id) : selection.add(item.id));
            updateSelection();
        });
        select.prepend(icon("check-off"));
        const element = el((heading.isFolder && photoView().period !== "none" ? "h3" : "h2") + ".month", { title: heading.text },
            el("span", {}, heading.text), el("span.soft", {}, heading.count.toLocaleString("fr")), select);
        element.heading = heading;
        select.setAttribute("aria-pressed", String(headingItems(heading).every(item => selection.has(item.id))));
        return element;
    });
}

function updatePhotoHeadings() {
    if (onPhotos()) {
        for (const element of $("content").querySelectorAll(".photos .month")) {
            element.querySelector("button").setAttribute("aria-pressed",
                String(selection.size > 0 && headingItems(element.heading).every(item => selection.has(item.id))));
        }
    }
}

function photosChanged() {
    selection.clear();
    anchor = null;
    rowLimit = ROWS_AT_ONCE;
    $("content").scrollTop = 0;
    render();
}

function setPhotoView(change) {
    savePrefs({ photos: { ...photoView(), ...change } });
    photosChanged();
}

function setPhotoFilter(change) {
    photoFilter = { ...photoFilter, ...change };
    photosChanged();
}

function photoChips() {
    const view = photoView();
    const mark = on => on ? "●" : "";
    const chip = (label, iconName, active, items) => el("button.chip", { type: "button", "aria-pressed": String(active), onclick: event => {
        const { left, bottom } = event.currentTarget.getBoundingClientRect();
        typeof items === "function" ? items(left, bottom + 4) : openMenu(left, bottom + 4, items);
    } }, icon(iconName), el("span", {}, label), typeof items !== "function" && icon("down"));
    const { saved, where, folder, favorites, kind } = photoFilter;
    const places = photoPlaces();
    const album = currentAlbum();

    return el("div.chips", {}, [
        isFiltered() && iconButton("Retirer les filtres", "close", () => setPhotoFilter(NO_FILTER)),
        chip(PERIODS[view.period][1], "sort", false, [
            ...Object.entries(PERIODS).map(([period, [label]]) => [label, "image", () => setPhotoView({ period }), mark(view.period === period)]),
            "-",
            ["Classer par dossier", "folder", () => setPhotoView({ byFolder: !view.byFolder }), mark(view.byFolder)],
            "-",
            ["Plus récentes d'abord", "down", () => setPhotoView({ oldest: false }), mark(!view.oldest)],
            ["Plus anciennes d'abord", "up", () => setPhotoView({ oldest: true }), mark(view.oldest)],
        ]),
        chip(album ? album.name : "Albums", "album", !!album, showAlbums),
        listing.items.length > 0 && view.period !== "none" && chip("Aller à", "search", false, jumpMenu),
        hasClouds() && chip(saved === null ? "Sauvegarde" : saved ? "Sauvegardées" : "Pas sauvegardées", saved === false ? "cloud-off" : "cloud", saved !== null, [
            ["Toutes", "image", () => setPhotoFilter({ saved: null }), mark(saved === null)],
            ["Sauvegardées dans un cloud", "cloud", () => setPhotoFilter({ saved: true }), mark(saved === true)],
            ["Pas sauvegardées", "cloud-off", () => setPhotoFilter({ saved: false }), mark(saved === false)],
        ]),
        chip(folder ? nameOf(folder) || placeOf(folder)?.name || folder : "Dossier", "folder", !!folder, photoFolderMenu),
        chip(where ? places[where][0] : "Lieu", where ? places[where][1] : "drive", !!where, [
            ["Partout", "all", () => setPhotoFilter({ where: null, folder: null }), mark(!where)],
            ...Object.entries(places).map(([key, [label, iconName]]) => [label, iconName, () => setPhotoFilter({ where: key, folder: null }), mark(where === key)]),
        ]),
        chip(kind ? KINDS[kind][0] : "Type", kind ? KINDS[kind][1] : "video", !!kind, [
            ["Photos et vidéos", "all", () => setPhotoFilter({ kind: null }), mark(!kind)],
            ...Object.entries(KINDS).map(([key, [label, iconName]]) => [label, iconName, () => setPhotoFilter({ kind: key }), mark(kind === key)]),
        ]),
        home.favorites.length > 0 && chip("Favoris", "star", favorites, () => setPhotoFilter({ favorites: !favorites })),
        !compact.matches && el("span.end", {},
            arrangedPhotos().items.length > 0 && el("span.soft.total", {}, countPhotos(arrangedPhotos().items)),
            iconButton("Actualiser (F5)", "refresh", refresh)),
    ].filter(Boolean));
}

function counted(items, keyOf) {
    const counts = new Map();
    items.forEach(item => counts.set(keyOf(item), (counts.get(keyOf(item)) ?? 0) + 1));
    return [...counts];
}

// The folders that have photos.
function photoFolderMenu(x, y) {
    const { where, folder } = photoFilter;
    const isThere = where && photoPlaces()[where][2];
    const folders = counted(listing.items.filter(item => !isThere || isThere(item)), item => item.parent)
        .map(([id, count]) => [id, count, pathText(id)])
        .sort((a, b) => collator.compare(a[2], b[2]));
    openMenu(x, y, [
        ["Tous les dossiers", "all", () => setPhotoFilter({ folder: null }), folder ? "" : "●"],
        "-",
        ...folders.map(([id, count, text]) => [text + " (" + count.toLocaleString("fr") + ")", isLocal(id) ? "folder" : "cloud",
            () => setPhotoFilter({ folder: id }), folder === id ? "●" : ""]),
    ]);
}

// Years first, then months, because there can be many of them.
function jumpMenu(x, y) {
    const dated = arrangedPhotos().items.filter(item => photoTime(item) > 0);
    const entries = (items, period, name, action) => counted(items, item => periodStart(photoTime(item), period))
        .sort((a, b) => b[0] - a[0])
        .map(([start, count]) => [name(start) + " (" + count.toLocaleString("fr") + ")", "image", () => action(start)]);
    const months = year => openMenu(x, y, entries(dated.filter(item => periodStart(photoTime(item), "year") === year), "month",
        start => periodName(start, "month"), start => showPeriod(start, "month")));
    openMenu(x, y, entries(dated, "year", start => periodName(start, "year"),
        photoView().period === "year" ? start => showPeriod(start, "year") : months));
}

function showPeriod(start, period) {
    const { items, headings } = arrangedPhotos();
    const index = items.findIndex(item => photoTime(item) > 0 && periodStart(photoTime(item), period) === start);
    if (index < 0) {
        return;
    }
    rowLimit = Math.max(rowLimit, index + ROWS_AT_ONCE);
    render();
    const cell = $("content").querySelector('.row[data-index="' + index + '"]');
    // The heading stays visible and would cover the photo otherwise.
    const heading = headings.has(index) ? cell.parentNode.querySelector(".month") : null;
    $("content").scrollTop += cell.getBoundingClientRect().top - $("content").getBoundingClientRect().top - (heading?.offsetHeight ?? 40);
}

// Cards and messages.

function photoHint() {
    if (onPhotos() && photoFilter.saved === true && onPhone() && knowsSaved() && arrangedPhotos().items.some(isDevicePhoto)) {
        return el("div.card", {}, icon("broom"), el("p", {}, "Ces photos ont une copie dans un cloud. Vous pouvez les retirer de ce téléphone."),
            button("", "Libérer de la place", freeSpace));
    }
    if (!onPhotos() || photoFilter.saved !== false || !knowsSaved() || !arrangedPhotos().items.length) {
        return null;
    }
    const text = countPhotos(arrangedPhotos().items) + plural(arrangedPhotos().items.length, " est seulement sur ", " sont seulement sur ") + thisDevice() + "."
        + (photos.failures.length ? " Un cloud n'a pas répondu : certaines y ont peut-être déjà une copie." : "");
    const enabled = home.backup?.enabled;
    return el("div.card", { id: "unsaved-card" }, icon("cloud-off"), el("p", {}, text),
        button("", enabled ? "Sauvegarder maintenant" : "Sauvegarde automatique…",
            enabled ? () => attempt(async () => {
                await call("backup.run");
                toast("La sauvegarde des photos est lancée.");
            }) : showBackup));
}

function noPhotos() {
    return el("div.empty", {}, !isFiltered() ? "Aucune photo trouvée."
        : currentAlbum() ? el("p", {}, "Cet album est vide. " + (compact.matches ? "Appuyez longuement sur une photo" : "Sélectionnez des photos") + ", puis choisissez « Ajouter à un album ».")
        : [el("p", {}, photoFilter.saved === false ? "Toutes ces photos ont une copie dans un cloud." : "Aucune photo ne correspond à ces filtres."),
            button("text", "Retirer les filtres", () => setPhotoFilter(NO_FILTER))]);
}
