// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// The two parts of the page with the photos: the ones of the camera and of all clouds,
// and the other folders, for example with screenshots or received pictures. Users can
// choose what belongs to the first part, see photochoice.js.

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

// What the user has chosen. The closest folder above a photo counts.
const addedFolders = () => home.prefs.photoFolders ?? [];
const hiddenFolders = () => home.prefs.photoHidden ?? [];
const SCREENSHOT_FOLDER = /screen.?shot|screen.?record|^captures?$|captures? d.écran/i;

// Everything that decides which folders belong to the first part.
const photoFolderKey = () => JSON.stringify([addedFolders(), hiddenFolders(), home.backup?.sources, home.places.map(place => place.id)]);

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
        knownFolders = { key, kinds: new Map(), choices: new Map([...addedFolders().map(id => [id, true]), ...hiddenFolders().map(id => [id, false])]) };
    }
    const { kinds, choices } = knownFolders;
    if (!kinds.has(dir)) {
        let choice = dir;
        while (!choices.has(choice)) {
            const parent = parentOf(choice);
            if (parent === choice) {
                choice = null;
                break;
            }
            choice = parent;
        }
        const isCamera = isLocal(dir) && isCameraFolder(dir);
        // The choice is the folder that it was made for.
        kinds.set(dir, { isCamera, choice, isShown: choice === null ? isCamera || !isLocal(dir) : choices.get(choice) });
    }
    return kinds.get(dir);
}

// Returns a function that says whether a photo belongs to the first part. One of its
// copies is enough, and then it doesn't matter which one is on this device.
function mainPhotos() {
    const { copies } = photoCopies();
    const kinds = new Map();
    const isMain = ({ parent }) => {
        kinds.has(parent) || kinds.set(parent, folderKind(parent).isShown);
        return kinds.get(parent);
    };
    return item => isMain(item) || !!copies.get(item.id)?.some(isMain);
}

// The other folder that a photo belongs to, if any. In a cloud, it's the one that the
// user doesn't want to see with everything in it.
function otherFolderOf(item) {
    const { isCamera, isShown, choice } = folderKind(item.parent);
    return isDevicePhoto(item) ? isCamera && isShown ? null : item.parent : isShown ? null : choice;
}

// Whether a photo is in the folder that was opened. It stays open after showing it in the
// first part, too.
const isInOpened = (item, dir) => isLocal(dir) ? item.parent === dir
    : (item.parent === dir || inside(item.parent, dir)) && (folderKind(dir).isShown || otherFolderOf(item) === dir);

// The other folders, as { id, items, name, cover }. The ones with the newest photos are
// first.
let knownOthers = { items: null };

function otherFolders() {
    const items = photos?.items ?? [];
    const key = photoFolderKey();
    if (knownOthers.items === items && knownOthers.key === key) {
        return knownOthers.found;
    }
    const folders = new Map();
    for (const item of items) {
        const id = otherFolderOf(item);
        if (id) {
            folders.has(id) ? folders.get(id).push(item) : folders.set(id, [item]);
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
    return id && el("label.card.folder-option", {},
        el("span.grow", {}, el("span", {}, "Montrer aussi dans Mes photos"), el("span.soft", {}, isLocal(id) ? "Pour ce dossier seulement" : "Avec ses sous-dossiers")),
        el("input.switch", { type: "checkbox", role: "switch", checked: folderKind(id).isShown, onchange: event => {
            (isLocal(id) ? showOnlyFolder : showFolder)(id, event.target.checked);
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
        !isLocal(id) && placeOf(id)?.id !== id && el("span.soft", {}, "Dans " + placeOf(id)?.name),
        folderKind(id).isShown && el("span.soft", {}, "Aussi dans Mes photos"))));
}

// Below the folders, or instead of them.
function photoFoldersHint() {
    const canSee = home.places.some(isDevicePlace);
    const choose = listing.items.length > 0 && el("div.empty.choose", {}, button("tonal", "Choisir les dossiers", showPhotoChoice, "folder"));
    if (onPhone() && !home.device.access) {
        return el("div.empty", {}, el("p", {}, canSee ? "MesDrives ne voit que les dossiers que vous avez autorisés." : "MesDrives n'a pas encore accès aux photos de ce téléphone."),
            button("tonal", canSee ? "Autoriser d'autres dossiers" : "Choisir", accessDialog));
    }
    return listing.loading ? null : otherFolders().length ? choose
        : el("div.empty", {}, el("p", {}, "Toutes vos photos sont déjà dans «\u00a0Mes photos\u00a0»."), choose && choose.firstChild);
}
