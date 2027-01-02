// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Choosing which folders of this device and of the clouds are in "Mes photos", see
// folders.js for what is shown without any choice.

"use strict";

// A change for a folder is also for everything in it, except for folders with their own
// choice.
function choosePhotoFolders(added, hidden) {
    savePrefs({ photoFolders: added, photoHidden: hidden });
    render();
}

function showFolder(id, isShown) {
    const others = list => list.filter(other => other !== id && !inside(other, id));
    const added = others(addedFolders());
    const hidden = others(hiddenFolders());
    Object.assign(home.prefs, { photoFolders: added, photoHidden: hidden });
    // Nothing has to be remembered for what is the same without a choice.
    if ([id, ...photoTree().dirs].some(dir => (dir === id || inside(dir, id)) && folderKind(dir).isShown !== isShown)) {
        (isShown ? added : hidden).push(id);
    }
    choosePhotoFolders(added, hidden);
}

// The same, but the folders in it stay as they are.
function showOnlyFolder(id, isShown) {
    const before = [...photoTree().dirs].filter(dir => inside(dir, id)).sort((a, b) => a.length - b.length)
        .map(dir => [dir, folderKind(dir).isShown]);
    const added = addedFolders().filter(other => other !== id);
    const hidden = hiddenFolders().filter(other => other !== id);
    (isShown ? added : hidden).push(id);
    Object.assign(home.prefs, { photoFolders: added, photoHidden: hidden });
    for (const [dir, wasShown] of before) {
        if (folderKind(dir).isShown !== wasShown) {
            (wasShown ? added : hidden).push(dir);
            // So that the next ones know about it.
            Object.assign(home.prefs, { photoFolders: [...added], photoHidden: [...hidden] });
        }
    }
    choosePhotoFolders(added, hidden);
}

// All folders with photos, by the place that contains them. A node is
// { id, name, own, items, dirs, children }. Its own photos are not in another folder.
let knownTree = { items: null };

function photoTree() {
    const items = photos?.items ?? [];
    const places = [...home.places, ...commonPlaces()];
    const key = JSON.stringify(places.map(place => [place.id, place.name]));
    if (knownTree.items === items && knownTree.key === key) {
        return knownTree;
    }
    const roots = new Map();
    const dirs = new Map();
    items.forEach(item => dirs.has(item.parent) ? dirs.get(item.parent).push(item) : dirs.set(item.parent, [item]));
    const newNode = (id, name) => ({ id, name, own: [], items: [], dirs: [], children: new Map() });
    for (const [dir, list] of dirs) {
        const place = placeOf(dir);
        if (!place) {
            continue;
        }
        let node = roots.get(place.id) ?? newNode(place.id, place.name);
        roots.set(place.id, node);
        const path = [node];
        for (const name of dir.slice(place.id.length).split("/").filter(Boolean)) {
            const child = node.children.get(name) ?? newNode(childOf(node.id, name), name);
            node.children.set(name, child);
            path.push(node = child);
        }
        node.own = list;
        for (const parent of path) {
            parent.items = parent.items.concat(list);
            parent.dirs.push(dir);
        }
    }
    // Nobody wants to open several folders that only contain the next one.
    const tidy = (node, isRootNode) => {
        let children = [...node.children.values()].map(child => tidy(child, false));
        if (!isRootNode && !node.own.length && children.length === 1) {
            return children[0];
        }
        const names = new Map(counted(children, child => child.name));
        children = children.map(child => names.get(child.name) > 1 && parentOf(child.id) !== node.id
            ? { ...child, name: nameOf(parentOf(child.id)) + " / " + child.name } : child);
        children.sort((a, b) => collator.compare(a.name, b.name));
        return { ...node, children };
    };
    return knownTree = { items, key, dirs: new Set(dirs.keys()), roots: new Map([...roots].map(([id, node]) => [id, tidy(node, true)])) };
}

let photoChoice = null;

function photoChoiceSummary() {
    const text = (title, ids) => {
        // Some may be in a cloud that was disconnected.
        const names = ids.filter(placeOf).map(pathText);
        return names.length > 3 ? title + plural(names.length, "", "%d dossiers") + "."
            : names.length > 0 && title + names.join(", ") + ".";
    };
    return [text("Pas affichés : ", hiddenFolders()), text("Ajoutés : ", addedFolders())].filter(Boolean).join(" ")
        || "L'appareil photo et tous vos clouds. Choisissez les dossiers du " + (onPhone() ? "téléphone" : "PC") + ", des clouds et les dossiers chiffrés à afficher.";
}

// From the settings, the page with the photos is opened first: it looks for them, and it
// shows what changes.
function showPhotoChoice() {
    onPhotos() && !view.id || (onPhotos() ? showPhotoPart() : go({ page: "photos" }));
    const dialog = new Dialog();
    const body = el("div.photo-choice");
    const actions = el("div.photo-choice");
    let path = [];

    const open = id => {
        id ? path.push(id) : path.pop();
        update();
        dialog.element.scrollTop = 0;
        body.querySelector("input, button")?.focus();
    };
    dialog.oncancel = () => path.length ? open() : dialog.close();

    const row = ({ id, name, iconName, details, isChecked, isMixed, change, children }) => {
        const input = el("input", { type: "checkbox", checked: isChecked, indeterminate: !!isMixed, onchange: event => {
            change(event.target.checked);
            update();
        } });
        input.dataset.id = id;
        return el("div.choice-row", {},
            el("label.check", {}, input, iconName && icon(iconName), el("span.grow", {}, el("span", {}, name), details && el("span.soft.small", {}, details))),
            children && iconButton("Dossiers de " + name, "chevron", () => open(id)));
    };
    const nodeRow = (node, iconName) => {
        const count = node.dirs.filter(dir => folderKind(dir).isShown).length;
        const isMixed = count > 0 && count < node.dirs.length;
        return row({
            id: node.id, name: node.name, iconName,
            details: !node.items.length ? "Aucune photo pour le moment"
                : countPhotos(node.items) + (isMixed ? " · " + plural(count, "%d dossier affiché", "%d dossiers affichés") + " sur " + node.dirs.length : ""),
            isChecked: node.dirs.length ? count === node.dirs.length : folderKind(node.id).isShown,
            isMixed, change: isShown => showFolder(node.id, isShown), children: node.children.length > 0,
        });
    };
    const ownRow = node => node.own.length > 0 && node.children.length > 0 && row({
        id: node.id + "#", name: "Photos sans sous-dossier", iconName: "image",
        details: countPhotos(node.own),
        isChecked: folderKind(node.id).isShown, change: isShown => showOnlyFolder(node.id, isShown),
    });
    const rows = node => [ownRow(node), ...node.children.map(child => nodeRow(child, "folder"))];

    const find = (nodes, id) => {
        for (const node of nodes) {
            const found = node.id === id ? node : find(node.children, id);
            if (found) {
                return found;
            }
        }
        return null;
    };

    const update = () => {
        const { roots } = photoTree();
        const focused = body.contains(document.activeElement) ? document.activeElement.dataset.id : null;
        const empty = place => ({ id: place.id, name: place.name, own: [], items: [], dirs: [], children: [] });
        const group = (title, list) => list.filter(Boolean).length > 0 && el("fieldset", {}, el("legend", {}, title), list);
        const current = path.length ? find(roots.values(), path.at(-1)) : null;
        if (path.length && !current) {
            path = [];
        }
        const devices = home.places.filter(place => isDevicePlace(place) && roots.has(place.id));
        // Searching a whole drive would take very long, so it can't be chosen.
        const deviceRows = place => devices.length === 1 || place.kind === "drive" ? rows(roots.get(place.id)) : nodeRow(roots.get(place.id), "folder");
        const choices = place => nodeRow(roots.get(place.id) ?? empty(place), placeIcon(place));
        const isLoading = !photos || photos.loading;

        dialog.element.querySelector("h1").textContent = current ? pathText(current.id) : "Dossiers de Mes photos";
        body.replaceChildren(...(current ? rows(current) : [
            el("p", {}, "Cochez ce que la page Mes photos doit montrer. Décocher ne supprime rien : ces photos restent dans «\u00a0Autres dossiers\u00a0»."),
            isLoading && el("div.waiting", {}, el("span.spinner"), "Recherche des photos…"),
            group(onPhone() ? "Ce téléphone" : "Ce PC", devices.flatMap(deviceRows)),
            onPhone() && !home.device.access && button("text", "Autoriser d'autres dossiers", () => {
                dialog.close();
                accessDialog();
            }, "phone"),
            !onPhone() && button("text", "Ajouter un dossier du PC", async () => {
                const id = await chooseFolder("Quel dossier afficher ?", "Afficher ce dossier", { places: isDevicePlace, start: null });
                if (id && home.places.some(place => place.id === id && place.kind === "drive")) {
                    toast("Choisissez un dossier de ce disque, et pas le disque entier.");
                } else if (id) {
                    showFolder(id, true);
                    load(true);
                    update();
                }
            }, "add"),
            group("Clouds", home.places.filter(place => place.kind === "cloud").map(choices)),
            group("Dossiers chiffrés", [...commonPlaces(), ...home.places.filter(place => place.kind === "vault")].map(choices)),
            el("p.soft.small", {}, "Une photo qui existe à deux endroits reste affichée si l'un des deux est coché."),
        ]).filter(Boolean));
        actions.replaceChildren(...[
            current ? button("text", "Retour", () => open())
                : (addedFolders().length > 0 || hiddenFolders().length > 0) && button("text", "Réglages de départ", () => {
                    choosePhotoFolders([], []);
                    update();
                }),
        ].filter(Boolean));
        focused && [...body.querySelectorAll("input")].find(input => input.dataset.id === focused)?.focus();
    };

    dialog.show("Dossiers de Mes photos", body, [actions, button("main", "Terminer", () => dialog.close())]);
    photoChoice = { update };
    dialog.done.then(() => photoChoice = null);
    update();
    return dialog.done;
}
