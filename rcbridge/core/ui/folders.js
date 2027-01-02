// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// The two parts of the page with the photos: the ones of the camera and of all clouds,
// and the other folders of this device, for example with screenshots or received
// pictures.

"use strict";

const OTHER_FOLDERS = "others";

// The part is the ID of the page: nothing, all other folders, or one of them.
const onFolders = () => onPhotos() && view.id === OTHER_FOLDERS;
const openedFolder = () => onPhotos() && view.id !== OTHER_FOLDERS && view.id || null;

// For going back to the same place.
let foldersScroll = 0;

// This is not remembered as another page: going back leads to the part above it.
const showPhotoPart = (id, scroll = 0) => go({ page: "photos", ...id && { id }, scroll }, false);
const leavePhotoPart = () => openedFolder() ? showPhotoPart(OTHER_FOLDERS, foldersScroll) : showPhotoPart();

const addedFolders = () => home.prefs.photoFolders ?? [];
const SCREENSHOT_FOLDER = /screen.?shot|screen.?record|^captures?$|captures? d.écran/i;

// Everything that decides which folders belong to the first part.
const photoFolderKey = () => JSON.stringify([addedFolders(), home.backup?.sources, home.places.map(place => place.id)]);

let knownFolders = { key: null };

// Whether it is a folder of the camera. On a PC, the folders that were chosen for the
// backup are the best answer.
function isCameraFolder(dir) {
    const isIn = source => dir === source || inside(dir, source);
    if (!onPhone()) {
        const sources = home.backup?.sources ?? [];
        return sources.length ? sources.some(isIn)
            : defaultSources().some(source => isIn(source) && !dir.slice(source.length).split("/").some(name => SCREENSHOT_FOLDER.test(name)));
    }
    // Memory cards have a folder for the camera, too.
    const place = placeOf(dir);
    const names = [place?.kind === "folder" && place.name, ...dir.slice(place?.id.length ?? 0).split("/")].filter(Boolean);
    return /^(DCIM|Camera)$/i.test(names[0]) && !names.some(name => SCREENSHOT_FOLDER.test(name));
}

function folderKind(dir) {
    const key = photoFolderKey();
    if (knownFolders.key !== key) {
        knownFolders = { key, kinds: new Map(), added: new Set(addedFolders()) };
    }
    if (!knownFolders.kinds.has(dir)) {
        knownFolders.kinds.set(dir, { isCamera: isCameraFolder(dir), isAdded: knownFolders.added.has(dir) });
    }
    return knownFolders.kinds.get(dir);
}

// Returns a function that says whether a photo belongs to the first part. What is in a
// cloud always does, and then it doesn't matter which copy is the one on this device.
function mainPhotos() {
    const { copies } = photoCopies();
    const kinds = new Map();
    const isMain = dir => {
        const { isCamera, isAdded } = folderKind(dir);
        return isCamera || isAdded;
    };
    return item => {
        if (!isDevicePhoto(item) || copies.has(item.id)) {
            return true;
        }
        kinds.has(item.parent) || kinds.set(item.parent, isMain(item.parent));
        return kinds.get(item.parent);
    };
}

// The other folders of this device, as { id, items, name, cover }. The ones with the
// newest photos are first.
let knownOthers = { items: null };

function otherFolders() {
    const items = photos?.items ?? [];
    const key = photoFolderKey();
    if (knownOthers.items === items && knownOthers.key === key) {
        return knownOthers.found;
    }
    const folders = new Map();
    for (const item of items) {
        if (isDevicePhoto(item) && !folderKind(item.parent).isCamera) {
            folders.has(item.parent) ? folders.get(item.parent).push(item) : folders.set(item.parent, [item]);
        }
    }
    const names = counted([...folders.keys()], id => folderName(id).toLowerCase());
    const isUnique = new Map(names.map(([name, count]) => [name, count === 1]));
    const found = [...folders].map(([id, list]) => {
        list.sort((a, b) => b.modified - a.modified);
        const name = folderName(id);
        return {
            id,
            items: list,
            // "Sent" alone says nothing, for example.
            name: isUnique.get(name.toLowerCase()) && !/^(sent|private)$/i.test(name) || isRoot(id) ? name : folderName(parentOf(id)) + " / " + name,
            cover: list.find(item => hasThumbnail(item) || !home.device.pictures && isImage(item)),
        };
    }).sort((a, b) => b.items[0].modified - a.items[0].modified);
    knownOthers = { items, key, found };
    return found;
}

const folderName = id => placeOf(id)?.id === id ? placeOf(id).name : nameOf(id) || id;
const openedFolderName = () => otherFolders().find(folder => folder.id === openedFolder())?.name ?? folderName(openedFolder());

// Two choices at the top of the page.
function photoParts() {
    const part = (label, id) => el("button", { type: "button", "aria-pressed": String((view.id ?? null) === id),
        onclick: () => (view.id ?? null) !== id && showPhotoPart(id) }, label);
    return onPhotos() && !openedFolder() && el("div.photo-parts", { role: "group", "aria-label": "Photos à afficher" },
        part("Mes photos", null), part("Autres dossiers", OTHER_FOLDERS));
}

// Above the photos of another folder.
function folderHint() {
    const id = openedFolder();
    return id && !folderKind(id).isCamera && el("label.card.folder-option", {},
        el("span.grow", {}, el("span", {}, "Montrer aussi dans Mes photos"), el("span.soft", {}, "Pour ce dossier seulement")),
        el("input.switch", { type: "checkbox", role: "switch", checked: folderKind(id).isAdded, onchange: event => {
            const others = addedFolders().filter(other => other !== id);
            savePrefs({ photoFolders: event.target.checked ? [...others, id] : others });
            toast(event.target.checked ? "Ces photos sont maintenant aussi dans «\u00a0Mes photos\u00a0»." : "Ces photos ne sont plus dans «\u00a0Mes photos\u00a0».");
        } }));
}

const folderImages = new Map();

function photoFolders() {
    return el("div.photo-folders", {}, otherFolders().map(({ id, name, items, cover }) =>
        el("button.photo-folder", { type: "button", title: pathText(id), "aria-label": name + ", " + countPhotos(items), onclick: () => {
            foldersScroll = $("content").scrollTop;
            showPhotoPart(id);
        } },
        el("span.picture", {}, cover ? ownImage(folderImages, cover, "/photo", 300) : icon(items.every(isVideo) ? "video" : "image")),
        el("b", {}, name),
        el("span.soft", {}, countPhotos(items)),
        folderKind(id).isAdded && el("span.soft", {}, "Aussi dans Mes photos"))));
}

// Below the folders, or instead of them.
function photoFoldersHint() {
    const canSee = home.places.some(isDevicePlace);
    if (onPhone() && !home.device.access) {
        return el("div.empty", {}, el("p", {}, canSee ? "MesDrives ne voit que les dossiers que vous avez autorisés." : "MesDrives n'a pas encore accès aux photos de ce téléphone."),
            button("tonal", canSee ? "Autoriser d'autres dossiers" : "Choisir", accessDialog));
    }
    return !listing.loading && !otherFolders().length && el("div.empty", {}, "Aucun autre dossier de " + thisDevice() + " ne contient de photos.");
}
