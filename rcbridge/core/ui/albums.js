// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Albums on the page with the photos. Nothing is copied or moved for them.

"use strict";

let albums = [];

async function loadAlbums() {
    const result = await attempt(() => call("albums"));
    if (result && JSON.stringify(result) !== JSON.stringify(albums)) {
        setAlbums(result);
    }
}

function setAlbums(result) {
    albums = result;
    if (photoFilter.album && !currentAlbum()) {
        photoFilter = { ...photoFilter, album: null };
    }
    onPhotos() && render();
}

const currentAlbum = () => albums.find(album => album.id === photoFilter.album);

// The photos that are in an album. A photo that was moved or that is only left in
// a cloud is still the same one.
let knownAlbums = { items: null };

function albumIds(album) {
    if (knownAlbums.items !== listing.items) {
        knownAlbums = { items: listing.items, ids: new Map() };
    }
    let ids = knownAlbums.ids.get(album);
    if (!ids) {
        const byId = new Set(album.items.map(photo => photo.id));
        const bySize = Map.groupBy ? Map.groupBy(album.items, photo => photo.size) : groupBySize(album.items);
        ids = new Set(listing.items.filter(item => byId.has(item.id)
            || bySize.get(item.size)?.some(photo => isSamePhoto(item, photo))).map(item => item.id));
        knownAlbums.ids.set(album, ids);
    }
    return ids;
}

function groupBySize(items) {
    const groups = new Map();
    items.forEach(item => groups.has(item.size) ? groups.get(item.size).push(item) : groups.set(item.size, [item]));
    return groups;
}

// The same photo is only shown once.
function albumPhotos(album) {
    const ids = albumIds(album);
    const { doubles } = photoCopies();
    return listing.items.filter(item => ids.has(item.id) && !doubles.has(item.id)).sort((a, b) => photoTime(b) - photoTime(a));
}

const albumEntries = items => items.map(({ id, name, size, modified }) => ({ id, name, size, modified }));

function albumName(title, value, action, run) {
    const dialog = new Dialog();
    const name = field("Nom de l'album", { value, maxLength: 100 });
    dialog.show(title, name.element, [
        button("text", "Annuler", () => dialog.close()),
        button("main", action, () => dialog.run(async () => {
            setAlbums(await run(name.input.value));
            dialog.close(true);
        })),
    ]);
    return dialog.done;
}

// The new album is the only one with this name.
async function createAlbum(items) {
    let created = null;
    await albumName("Nouvel album", "", "Créer", async name => {
        const result = await call("albums.create", { name, items: albumEntries(items) });
        created = result.find(album => album.name === name.trim());
        return result;
    });
    return created;
}

function albumButton(album, details, onclick, mark) {
    const cover = albumPhotos(album).find(hasThumbnail);
    return el("button.album", { type: "button", onclick, "aria-pressed": mark === undefined ? undefined : String(mark) },
        el("span.cover", {}, cover ? thumbnail(cover, "/photo").cloneNode() : icon("album")),
        el("b", {}, album.name), el("span.soft", {}, details), mark && el("span.chosen", {}, icon("check")));
}

const albumDetails = album => albumPhotos(album).length ? countPhotos(albumPhotos(album)) : listing.loading ? "…" : "Vide";

function showAlbums() {
    const dialog = new Dialog();
    dialog.show("Albums", albums.length ? el("div.albums", {}, albums.map(album => albumButton(album, albumDetails(album), () => {
        dialog.close();
        view.id && showPhotoPart();
        setPhotoFilter({ ...NO_FILTER, album: album.id });
    }))) : el("p", {}, "Un album regroupe des photos sans les déplacer. " + (compact.matches ? "Appuyez longuement sur une photo" : "Sélectionnez des photos")
        + ", puis choisissez « Ajouter à un album »."), [
        button("text", "Fermer", () => dialog.close()),
        button("tonal", "Nouvel album", async () => {
            const album = await createAlbum([]);
            if (album) {
                dialog.close();
                showAlbums();
            }
        }, "add"),
    ]);
}

// Choosing an album that already has all of these photos removes them again.
function addToAlbum(items) {
    const change = async album => {
        const ids = albumIds(album);
        const isAdded = items.every(item => ids.has(item.id));
        return isAdded ? removeFromAlbum(items, album) : dialog.run(async () => {
            setAlbums(await call("albums.change", { id: album.id, add: albumEntries(items.filter(item => !ids.has(item.id))) }));
            finish(album);
        });
    };
    const finish = album => {
        dialog.close();
        toast("Ajouté à l'album « " + album.name + " ».");
        selection.size && clearSelection();
    };
    const create = async () => {
        const album = await createAlbum(items);
        album && finish(album);
    };
    if (!albums.length) {
        return createAlbum(items).then(album => {
            if (album) {
                toast("Ajouté à l'album « " + album.name + " ».");
                selection.size && clearSelection();
            }
        });
    }
    const dialog = new Dialog();
    dialog.show(plural(items.length, "Ajouter à un album", "Ajouter %d éléments à un album"), el("div.albums", {}, albums.map(album =>
        albumButton(album, albumDetails(album), () => change(album).then(removed => removed === true && dialog.close()),
            items.every(item => albumIds(album).has(item.id))))), [
        button("text", "Annuler", () => dialog.close()),
        button("tonal", "Nouvel album", create, "add"),
    ]);
}

// The album may know these photos by another copy.
async function removeFromAlbum(items, album = currentAlbum()) {
    const remove = album.items.filter(photo => items.some(item => item.id === photo.id || isSamePhoto(item, photo))).map(photo => photo.id);
    const result = await attempt(() => call("albums.change", { id: album.id, remove }));
    if (result) {
        setAlbums(result);
        toast("Retiré de l'album « " + album.name + " ».");
        selection.size && clearSelection();
    }
    return !!result;
}

const albumEntry = items => onPhotos() && items.length > 0 && ["Ajouter à un album…", "album", () => addToAlbum(items)];
const albumRemoveEntry = items => onPhotos() && currentAlbum() && items.length > 0
    && ["Retirer de l'album", "album", () => removeFromAlbum(items)];

// Shown above the photos of an album.
function albumHint() {
    const album = onPhotos() && currentAlbum();
    return album && el("div.card", { id: "album-card" }, icon("album"), el("p", {}, el("b", {}, album.name)),
        button("", "Renommer", () => albumName("Renommer l'album", album.name, "Renommer", name => call("albums.rename", { id: album.id, name }))),
        button("", "Supprimer l'album", async () => {
            if (await confirmDialog("Supprimer l'album ?", ["« " + album.name + " »", "Les photos ne sont pas supprimées."], "Supprimer l'album")) {
                await attempt(async () => setAlbums(await call("albums.delete", { id: album.id })));
            }
        }));
}
