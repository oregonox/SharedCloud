// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

const SORTS = {
    name: { label: "Nom", ascending: "de A à Z", descending: "de Z à A" },
    modified: { label: "Date de modification", ascending: "plus anciens d'abord", descending: "plus récents d'abord", down: true },
    created: { label: "Date de création", ascending: "plus anciens d'abord", descending: "plus récents d'abord", down: true },
    size: { label: "Taille", ascending: "plus petits d'abord", descending: "plus gros d'abord", down: true },
    type: { label: "Type de fichier", ascending: "de A à Z", descending: "de Z à A" },
};
const IMAGES = new Set(["avif", "bmp", "gif", "ico", "jfif", "jpeg", "jpg", "png", "webp"]);
// Android can show these too.
const PHONE_IMAGES = new Set(["dng", "heic", "heif", ...IMAGES]);
const VIDEOS = new Set(["3gp", "avi", "m4v", "mkv", "mov", "mp4", "mpg", "mts", "webm"]);
const TEXTS = new Set(("bat c cfg cmd conf cpp cs css csv go h htm html ini java js json kt log md properties ps1 py " +
    "sh sql srt svg toml ts tsv txt vcf xml yaml yml").split(" "));
const FOLDER_ICONS = { desktop: "desktop", documents: "file", downloads: "download", pictures: "image", music: "music", videos: "video" };
// Asking the clouds for all creation dates would take too long.
const MAX_CREATED_DIRS = 50;

// How long to wait for a cloud before showing what is kept on the device.
const KEPT_DELAY = 2500;

// Phones need too long for showing thousands of rows at once.
const ROWS_AT_ONCE = 200;

let home = { places: [], hidden: [], favorites: [], contents: [], offline: [], prefs: {}, common: { clouds: [] }, device: {} };
// What is shown: { page: "common" | "all" | "favorites" | "offline" | "photos" | "dir" | "large" | "doubles" | "trash"
// | "settings", id }.
let view = { page: "all" };
let past = [];
let listing = { items: [], failures: [], loading: false, places: new Set() };
let shown = [];
let selection = new Set();
let anchor = null;
let clipboard = null;
let searching = null;
let created = { dates: new Map(), dirs: new Set() };
let generation = 0;
let rowLimit = ROWS_AT_ONCE;
// Where to continue after going back.
let restoreScroll = 0;

const onPhone = () => home.device.platform === "android";
const thisDevice = () => onPhone() ? "ce téléphone" : "ce PC";
const otherDevice = () => onPhone() ? "votre PC" : "votre téléphone";

// IDs are paths, see rules.go.

const isLocal = id => /^([a-zA-Z]:)?\//.test(id);
const isRoot = id => isLocal(id) ? /^([a-zA-Z]:)?\/$/.test(id) || /^\/\/[^/]+(\/[^/]*)?\/?$/.test(id) : id.endsWith(":");
const childOf = (dir, name) => dir + (/[:/]$/.test(dir) ? "" : "/") + name;
const inside = (id, dir) => isLocal(id) === isLocal(dir) && id !== dir && id.startsWith(childOf(dir, ""));

function parentOf(id) {
    if (isRoot(id)) {
        return id;
    }
    const start = isLocal(id) ? id.indexOf("/") : id.indexOf(":");
    const end = id.lastIndexOf("/");
    return end <= start ? id.slice(0, start + 1) : id.slice(0, end);
}

const nameOf = id => id.slice(childOf(parentOf(id), "").length);

function extension(name) {
    const index = name.lastIndexOf(".");
    return index > 0 ? name.slice(index + 1).toLowerCase() : "";
}

const isImage = item => !item.dir && (home.device.pictures ? PHONE_IMAGES : IMAGES).has(extension(item.name));
const isVideo = item => !item.dir && VIDEOS.has(extension(item.name));
// Getting a picture of a video from a cloud takes longer, so only do that where
// it is expected.
const hasThumbnail = item => home.device.pictures && (isImage(item) || isVideo(item) && (isLocal(item.id) || onPhotos()));
const onPhotos = () => view.page === "photos" && !searching;
// Large pictures instead of rows.
const isGrid = () => onPhotos() || !!home.prefs.grid && !searching && !isCleaning() && view.page !== "trash";
const isText = item => !item.dir && TEXTS.has(extension(item.name));

// Places.

const COMMON = { id: "", name: "Commun", kind: "common" };

function commonPlace() {
    return home.common.files ? { ...COMMON, id: home.common.files } : null;
}

// The place that contains something. More specific ones win.
function placeOf(id) {
    const places = [commonPlace(), ...home.places].filter(Boolean);
    return places.filter(place => place.id === id || inside(id, place.id))
        .sort((a, b) => b.id.length - a.id.length)[0];
}

function placeIcon(place) {
    switch (place.kind) {
        case "common": return "sync";
        case "vault": return "lock";
        case "cloud": return "cloud";
        case "drive": return "drive";
        case "phone": return "phone";
        default: return FOLDER_ICONS[place.type] ?? "folder";
    }
}

// Everything on the device, not in a cloud.
const isDevicePlace = place => ["folder", "drive", "phone"].includes(place.kind);
const vaultCloud = place => place.wrapped?.split(":")[0];
function originClass(place) {
    if (!place || isDevicePlace(place)) {
        return "pc";
    }
    return "o" + home.places.filter(p => p.kind === "cloud" || p.kind === "vault")
        .findIndex(p => p.id === place.id) % 5;
}

// The folder that is shown, if there is a single one.
function currentDir() {
    if (searching) {
        return null;
    }
    return view.page === "common" ? home.common.files ?? null : view.page === "dir" ? view.id : null;
}

// The pages with encrypted folders. The common folder is first.
const vaultPages = () => [home.common.active && { page: "common" },
    ...home.places.filter(p => p.kind === "vault").map(p => ({ page: "dir", id: p.id }))].filter(Boolean);

// The entry of the menu that the current page belongs to.
function currentTab() {
    switch (view.page) {
        case "settings": case "photos": case "vaults": return view.page;
        case "common": return "vaults";
        case "large": case "doubles": case "trash": return "settings";
        case "dir": return placeOf(view.id)?.kind === "vault" ? "vaults" : "drives";
        default: return "drives";
    }
}

// What was last shown in the parts that have several pages.
const lastPages = {};

function rememberPage() {
    const place = view.page === "dir" ? placeOf(view.id) : null;
    if (isCleaning() || view.page === "trash") {
        return;
    }
    if (view.page !== "dir" || place) {
        lastPages[currentTab()] = place ? { page: "dir", id: place.id } : { page: view.page };
    }
}

function openTab(tab) {
    const last = lastPages[tab];
    // It may have been removed in the meantime.
    const exists = last && (last.page !== "dir" || home.places.some(p => p.id === last.id))
        && (last.page !== "common" || home.common.active);
    past = [];
    go(exists ? last : { page: tab === "drives" ? "all" : tab }, false);
}

// The menu at the bottom of small screens. Large ones have everything in the
// sidebar.
function renderTabs() {
    // The keyboard needs the space while searching.
    $("tabs").hidden = !compact.matches || !!searching;
    const tab = (id, label, iconName) => el("button.tab", { type: "button", onclick: () => openTab(id),
        "aria-current": currentTab() === id && "page" }, el("span.pill", {}, icon(iconName)), el("span", {}, label));
    $("tabs").replaceChildren(
        tab("vaults", "Chiffrés", "lock"),
        tab("drives", "Drives", "cloud"),
        el("button.tab.main-tab", { type: "button", id: "add", onclick: openAddMenu }, el("span.pill", {}, icon("add")), el("span", {}, "Ajouter")),
        tab("photos", "Photos", "image"),
        tab("settings", "Paramètres", "settings"));
}

function renderSidebar() {
    renderTabs();
    const chips = compact.matches;
    const entry = (label, iconName, target) => {
        const current = target.page === view.page && (target.page !== "dir" || target.id === view.id
            || (placeOf(view.id)?.id === target.id));
        const id = target.page === "common" ? home.common.files : target.id;
        return el("button.place", {
            type: "button",
            onclick: () => {
                if (chips) {
                    // Going back from any of them leads to the start page.
                    past = [];
                    go(target, false);
                } else {
                    go(target);
                }
            },
            title: label,
            "aria-current": current && "page",
            "data-drop": id,
        }, icon(iconName), el("span", {}, label));
    };
    // They are added in the menu of a file, so there is no need for an empty page.
    const favorites = (home.favorites.length > 0 || view.page === "favorites")
        && entry("Favoris", "star", { page: "favorites" });
    const kept = (home.offline.length > 0 || view.page === "offline")
        && entry("Hors connexion", "offline", { page: "offline" });
    const allPhotos = entry("Photos", "image", { page: "photos" });
    const place = p => entry(p.name, placeIcon(p), { page: "dir", id: p.id });

    const clouds = home.places.filter(p => p.kind === "cloud");
    const vaults = [
        home.common.active && entry("Commun", "sync", { page: "common" }),
        ...home.places.filter(p => p.kind === "vault").map(p => place(p)),
    ].filter(Boolean);

    if (chips) {
        const scroll = $("sidebar").scrollLeft;
        const entries = { vaults, drives: [
            entry("Tout", "all", { page: "all" }),
            favorites,
            kept,
            ...clouds.map(p => place(p)),
            ...home.places.filter(isDevicePlace).map(p => place(p)),
        ].filter(Boolean) }[currentTab()] ?? [];
        $("sidebar").hidden = !!searching || !entries.length;
        $("sidebar").replaceChildren(...entries);
        $("sidebar").scrollLeft = scroll;
        return;
    }

    $("sidebar").hidden = false;
    $("sidebar").replaceChildren(
        ...[
            entry("Tout", "folder", { page: "all" }),
            allPhotos,
            favorites,
            kept,
            el("h2", {}, "Dossiers chiffrés"),
            vaults.length ? vaults : entry("Créer", "lock", { page: "vaults" }),
            clouds.length > 0 && el("h2", {}, "Clouds"),
            clouds.map(p => place(p)),
            el("h2", {}, onPhone() ? "Ce téléphone" : "Ce PC"),
            home.places.filter(isDevicePlace).map(p => place(p)),
            el("div.space"),
            entry("Paramètres", "settings", { page: "settings" }),
        ].flat().filter(Boolean));
}

// Whether there is nothing above the current page.
function atTop() {
    const dir = currentDir();
    // Other pages can also open the settings.
    return !searching && !(currentTab() === "settings" && past.length) && !isCleaning() && view.page !== "trash" && (!dir || placeOf(dir)?.id === dir);
}

// The bar at the top of small screens. It has everything that is in the toolbar
// or in the menus of large screens.
function renderTop() {
    const small = compact.matches;
    document.body.classList.toggle("compact", small);
    document.body.classList.toggle("searching", !!searching);
    const items = small ? selectedItems() : [];
    $("back").replaceChildren(icon(items.length ? "close" : "back"));
    $("back").hidden = small && !items.length && atTop();
    if (!small) {
        return $("actions").replaceChildren();
    }

    if (items.length) {
        $("crumbs").replaceChildren(el("b", {}, items.length.toLocaleString("fr")));
        if (isTrash()) {
            return $("actions").replaceChildren(
                iconButton("Restaurer", "undo", () => restoreTrash(items)),
                iconButton("Supprimer définitivement", "delete", () => emptyTrash(items)));
        }
        $("actions").replaceChildren(
            iconButton("Copier", "copy", () => copySelection(false)),
            iconButton("Déplacer", "cut", () => copySelection(true)),
            iconButton("Supprimer", "delete", deleteSelection),
            iconButton("Plus d'actions", "more", selectionMenu));
        return;
    }
    const title = searching ? "" : atTop() || !currentDir()
        ? { vaults: "Dossiers chiffrés", drives: "Mes drives", photos: "Photos", settings: PAGE_TITLES[view.page] ?? "Paramètres" }[currentTab()] : nameOf(currentDir());
    $("crumbs").replaceChildren(el("span", { title }, title), onPhotos() && arrangedPhotos().items.length ? el("span.soft.total", {}, arrangedPhotos().items.length.toLocaleString("fr")) : "");
    $("actions").replaceChildren(...[
        view.page !== "settings" && !searching && iconButton("Rechercher", "search", openSearch),
        view.page !== "settings" && iconButton("Affichage", "more", viewMenu),
    ].filter(Boolean));
}

function viewMenu() {
    const dir = currentDir();
    openMenu(0, 0, [
        dir && ["Nouveau dossier", "folder", createFolder],
        !home.common.active && ["Dossier chiffré dans tous mes clouds", "lock", setupCommon],
        favoriteDirEntry(),
        offlineDirEntry(),
        gridEntry(),
        onPhotos() && ["Albums…", "album", showAlbums],
        onPhotos() && onPhone() && hasClouds() && ["Libérer de la place…", "broom", freeSpace],
        onPhotos() && onPhone() && ["Corbeille", "delete", () => go({ page: "trash" })],
        shown.some(item => !item.isPlace) && ["Tout sélectionner", "copy", selectAll],
        [home.prefs.hidden ? "Masquer les fichiers cachés" : "Afficher les fichiers cachés", "eye", toggleHidden],
        onPhone() && ["Fichiers du téléphone", "phone", accessDialog],
        ["Actualiser", "refresh", refresh],
    ]);
}

const gridEntry = () => !onPhotos() && !searching && (home.prefs.grid
    ? ["Affichage liste", "list", toggleGrid] : ["Affichage photo", "grid", toggleGrid]);

function toggleGrid() {
    savePrefs({ grid: !home.prefs.grid });
    $("content").scrollTop = 0;
    rowLimit = ROWS_AT_ONCE;
    render();
}

function selectionMenu() {
    const items = selectedItems();
    const single = items.length === 1 ? items[0] : null;
    openMenu(0, 0, [
        mergeEntry(items),
        albumEntry(items),
        albumRemoveEntry(items),
        favoriteEntry(items),
        offlineEntry(items),
        single && ["Renommer", "edit", renameSelection],
        items.some(item => !isLocal(item.id)) && ["Télécharger", "download", downloadSelection],
        onPhone() && items.every(item => !item.dir) && ["Partager", "share", shareSelection],
        single && !single.dir && ["Ouvrir avec…", "open", () => {
            clearSelection();
            openItem(single, { choose: true });
        }],
        single && (searching || ["favorites", "offline", "photos", "large", "doubles"].includes(view.page)) && ["Ouvrir le dossier qui le contient", "folder", () => go({ page: "dir", id: single.parent })],
        ["Tout sélectionner", "copy", selectAll],
    ]);
}

const shareItems = items => attempt(() => call("device.share", { ids: items.map(item => item.id) }));

function shareSelection() {
    const items = selectedItems();
    clearSelection();
    shareItems(items);
}

function openSearch() {
    startSearch(false);
    $("query").focus();
}

function renderCrumbs() {
    renderTop();
    if (compact.matches) {
        return;
    }
    const crumbs = $("crumbs");
    const parts = [];
    const add = (label, action, id) => {
        if (parts.length) {
            parts.push(icon("chevron"));
        }
        parts.push(el("button", { type: "button", onclick: action, title: label, "data-drop": id }, el("span", {}, label)));
    };

    if (searching) {
        add("Recherche", () => {});
    } else if (view.page === "settings") {
        add("Paramètres", () => {});
    } else if (view.page === "all") {
        add("Tout", refresh);
    } else if (view.page === "favorites") {
        add("Favoris", refresh);
    } else if (view.page === "offline") {
        add("Hors connexion", refresh);
    } else if (view.page === "photos") {
        add("Photos", refresh);
    } else if (view.page === "vaults") {
        add("Dossiers chiffrés", () => {});
    } else if (PAGE_TITLES[view.page]) {
        add("Paramètres", () => go({ page: "settings" }));
        add(PAGE_TITLES[view.page], refresh);
    } else {
        const dir = currentDir();
        const place = dir ? placeOf(dir) : COMMON;
        const root = place?.id ?? (dir && !isLocal(dir) ? dir.split(":")[0] + ":" : dir);
        add(place?.name ?? root, () => go(place?.kind === "common" ? { page: "common" } : { page: "dir", id: root }), root);
        let path = root ?? "";
        for (const name of (dir ?? "").slice(path.length).split("/").filter(Boolean)) {
            path = childOf(path, name);
            const id = path;
            add(name, () => go({ page: "dir", id }), id);
        }
    }
    crumbs.replaceChildren(...parts);
    crumbs.scrollLeft = crumbs.scrollWidth;
    $("back").disabled = !past.length && !searching;
}

// Navigation.

function go(target, remember = true) {
    if (target.page === "common" && !home.common.files) {
        target = home.common.active ? target : { page: "all" };
    } else if (target.page === "dir" && target.id === home.common.files) {
        target = { page: "common" };
    } else if (target.page === "vaults") {
        // This page only explains how to create one.
        target = vaultPages()[0] ?? target;
    }
    if (remember && (target.page !== view.page || target.id !== view.id)) {
        past.push({ ...view, scroll: searching ? 0 : $("content").scrollTop });
        past = past.slice(-100);
    }
    stopSearch(false);
    leaveCleaning(target);
    if (view.page === "photos" && photos?.loading) {
        photos.loading = false;
        photos.time = 0;
        call("search.stop").catch(() => {});
    }
    view = target;
    rememberPage();
    restoreScroll = target.scroll ?? 0;
    rowLimit = Math.max(ROWS_AT_ONCE, Math.ceil(restoreScroll / (isGrid() ? 12 : 50)) + 50);
    selection.clear();
    anchor = null;
    listing = { items: [], failures: [], loading: false, places: new Set() };
    render();
    if (target.page !== "settings") {
        $("sidebar").querySelector("[aria-current]")?.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
    load();
}

const startPage = () => ({ page: home.common.files ? "common" : "all" });

function goBack() {
    if (searching) {
        stopSearch();
    } else if (past.length) {
        go(past.pop(), false);
    } else if (compact.matches && view.page !== startPage().page) {
        // Everything that has a parent is below the start page.
        atTop() || !currentDir() ? go(startPage(), false) : go({ page: "dir", id: parentOf(currentDir()) }, false);
    }
}

// The back button of Android. This returns whether there was something to do.
function appBack() {
    const dialog = [...document.querySelectorAll("dialog[open]")].at(-1);
    if (menu) {
        closeMenu();
    } else if (dialog) {
        // This does nothing while something is running.
        dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
    } else if (selection.size) {
        clearSelection();
    } else if (searching || past.length || view.page !== startPage().page) {
        goBack();
    } else {
        return false;
    }
    return true;
}

function goUp() {
    const dir = currentDir();
    if (!dir || searching) {
        return goBack();
    }
    const place = placeOf(dir);
    if (place?.id === dir || isRoot(dir)) {
        return go({ page: "all" });
    }
    go({ page: "dir", id: parentOf(dir) });
}

async function refreshHome() {
    home = await call("home");
    renderSidebar();
}

// Loading.

const visible = item => !item.dir || !home.hidden.includes(item.id);

async function load(forget = false) {
    const own = ++generation;
    created = { dates: new Map(), dirs: new Set() };
    if (view.page === "settings") {
        return renderSettings();
    }

    if (view.page === "favorites") {
        return loadFavorites(own, forget);
    }
    if (view.page === "offline") {
        return loadOffline(own, forget);
    }
    if (view.page === "photos") {
        return loadPhotos(own, forget);
    }
    if (isCleaning()) {
        return loadClean(own, forget);
    }
    if (view.page === "trash") {
        return loadTrash(own);
    }

    // The contents of the first ones are shown, while the other ones are shown
    // like folders.
    let opened = [];
    let places = [];
    if (view.page === "all") {
        const isOpen = p => p.kind === "cloud" || p.open;
        opened = home.places.filter(isOpen);
        places = [commonPlace(), ...home.places.filter(p => !isOpen(p))].filter(Boolean);
    } else if (currentDir()) {
        const dir = currentDir();
        opened = [{ id: dir }];
        places = home.places.filter(p => p.kind === "vault" && p.wrapped && parentOf(p.wrapped) === dir && !isRoot(p.wrapped));
    }

    const placeItems = places.map(p => ({ id: p.id, name: p.name, dir: true, size: -1, modified: 0, isPlace: true, place: p }));
    const loaded = new Map();
    const failures = [];
    let pending = opened.length;
    // Places whose real contents are not known yet.
    const early = new Set();
    const publish = () => {
        listing = {
            items: [...placeItems, ...[...loaded.values()].flat()],
            failures,
            loading: pending > 0,
            onlyKept: early.size > 0,
            places: new Set(places.map(p => p.id)),
        };
        const ids = new Set(listing.items.map(item => item.id));
        selection = new Set([...selection].filter(id => ids.has(id)));
        render();
        if (restoreScroll && !pending) {
            $("content").scrollTop = restoreScroll;
            restoreScroll = 0;
        }
    };
    // Keep showing the old files while refreshing.
    if (listing.items.length === 0) {
        publish();
    }

    const parts = (place, items) => items.filter(visible).map(item => ({ ...item, parent: place.id, place }));
    await Promise.all(opened.map(async place => {
        const showKept = async () => {
            const items = await keptItems(place.id);
            if (own === generation && !loaded.has(place.id) && items.length) {
                loaded.set(place.id, parts(place, items));
                return true;
            }
        };
        // Without a connection, it takes long until it is certain that there is none.
        const timer = setTimeout(async () => {
            if (await showKept()) {
                early.add(place.id);
                publish();
            }
        }, KEPT_DELAY);
        try {
            const items = await call("list", { id: place.id, forget });
            early.delete(place.id);
            if (own !== generation) {
                return;
            }
            loaded.set(place.id, parts(place, items));
        } catch (error) {
            early.delete(place.id);
            const hasKept = await showKept() || loaded.has(place.id);
            failures.push({ name: place.name, message: error.message + (hasKept ? " Seuls les fichiers gardés hors connexion sont affichés." : "") });
        } finally {
            clearTimeout(timer);
        }
        if (own === generation) {
            pending--;
            publish();
            loadCreated();
        }
    }));
}

async function loadFavorites(own, forget) {
    const publish = (items, failures, loading) => {
        const details = item => ({ ...item, parent: item.parent ?? parentOf(item.id), place: placeOf(item.id) ?? { id: item.id } });
        listing = { items: items.filter(visible).map(details), failures, loading, places: new Set() };
        const ids = new Set(listing.items.map(item => item.id));
        selection = new Set([...selection].filter(id => ids.has(id)));
        render();
    };
    if (!listing.items.length) {
        // The names are already known, but asking the clouds takes longer.
        publish(home.favorites, [], home.favorites.length > 0);
    }
    try {
        const { items, failures } = await call("favorites", { forget });
        if (own !== generation) {
            return;
        }
        // One message for each cloud is enough.
        const byPlace = new Map(failures.map(({ name, message }) => [placeOf(name)?.name ?? "", message]));
        publish(items, [...byPlace].map(([name, message]) => ({ name, message })), false);
        if (restoreScroll) {
            $("content").scrollTop = restoreScroll;
            restoreScroll = 0;
        }
        loadCreated();
    } catch (error) {
        own === generation && publish(home.favorites, [{ message: error.message }], false);
    }
}

async function refresh() {
    if (searching) {
        return startSearch(searching.everywhere);
    }
    // Maybe it was only the connection.
    thumbnails.forEach((image, key) => image.failed && thumbnails.delete(key));
    await refreshHome();
    await load(true);
}

// Creation dates need more requests, so only ask for them if they are used.
async function loadCreated() {
    if (order().sort !== "created") {
        return;
    }
    const current = created;
    const dirs = [...new Set(listing.items.filter(item => !item.isPlace && !isLocal(item.id)).map(item => item.parent))]
        .filter(dir => !current.dirs.has(dir)).slice(0, MAX_CREATED_DIRS);
    dirs.forEach(dir => current.dirs.add(dir));

    const worker = async () => {
        for (let dir = dirs.shift(); dir; dir = dirs.shift()) {
            try {
                Object.entries(await call("created", { id: dir })).forEach(([id, date]) => current.dates.set(id, date));
            } catch {
                // The date of the last change is used instead.
            }
            if (current === created) {
                render();
            }
        }
    };
    await Promise.all([worker(), worker(), worker(), worker()]);
}

// Order.

const order = () => ({ sort: "name", descending: false, dirsFirst: true, ...home.prefs.order });
const collator = new Intl.Collator("fr", { numeric: true, sensitivity: "accent" });

function savePrefs(prefs) {
    Object.assign(home.prefs, prefs);
    call("prefs", prefs).catch(error => toast(error.message));
}

function setOrder(change) {
    const next = { ...order(), ...change };
    if (change.sort && change.descending === undefined) {
        next.descending = !!SORTS[change.sort].down;
    }
    savePrefs({ order: next });
    render();
    loadCreated();
}

const dateOf = item => order().sort === "created"
    ? created.dates.get(item.id) || item.created || item.modified : item.modified;

function sortItems(items) {
    const { sort, descending, dirsFirst } = order();
    const direction = descending ? -1 : 1;
    const byName = (a, b) => collator.compare(a.name, b.name) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
    // What is unknown always comes last.
    const by = value => (a, b) => {
        const [x, y] = [value(a), value(b)];
        const known = (y > 0 || (sort === "size" && y === 0)) - (x > 0 || (sort === "size" && x === 0));
        return known || (x - y) * direction || byName(a, b);
    };
    const compare = {
        name: (a, b) => byName(a, b) * direction,
        modified: by(item => item.modified),
        created: by(dateOf),
        size: by(item => item.size),
        type: (a, b) => (a.dir - b.dir || collator.compare(a.dir ? "" : extension(a.name), b.dir ? "" : extension(b.name)))
            * direction || byName(a, b),
    }[sort];

    return items.filter(item => home.prefs.hidden || !item.hidden)
        .sort((a, b) => (dirsFirst && b.dir - a.dir) || compare(a, b));
}

// Rendering.

function render() {
    renderSidebar();
    renderCrumbs();
    if (view.page !== "settings" || searching) {
        renderToolbar();
        renderFiles();
    }
    renderBottom();
}

compact.addEventListener("change", () => {
    closeMenu();
    render();
    if (view.page === "settings" && !searching) {
        renderSettings();
    }
});

function renderToolbar() {
    const bar = $("toolbar");
    const dir = currentDir();
    const items = selectedItems();
    const parts = [];

    // The height must stay the same, otherwise a double click would hit another
    // file.
    if (searching?.canChoose && !items.length) {
        for (const [label, everywhere] of [["Dans ce dossier", false], ["Partout", true]]) {
            parts.push(el("button.chip", {
                type: "button",
                "aria-pressed": String(searching.everywhere === everywhere),
                onclick: () => searching.everywhere !== everywhere && startSearch(everywhere),
            }, label));
        }
    }
    if (onPhotos() && !items.length) {
        const scroll = bar.querySelector(".chips")?.scrollLeft ?? 0;
        bar.replaceChildren(photoChips());
        bar.firstChild.scrollLeft = scroll;
        return;
    }
    if (isTrash() || isCleaning() && !searching && (compact.matches || !items.length)) {
        return bar.replaceChildren(isTrash() ? trashBar(items) : cleanBar());
    }
    if (compact.matches) {
        // The other things are in the top bar.
    } else if (items.length) {
        parts.push(
            el("span.count", {}, plural(items.length, "%d sélectionné", "%d sélectionnés")),
            button("text", "Copier", () => copySelection(false), "copy"),
            button("text", "Couper", () => copySelection(true), "cut"),
            items.length === 1 && button("text", "Renommer", renameSelection, "edit"),
            items.some(item => !isLocal(item.id)) && button("text", "Télécharger", downloadSelection, "download"),
            button("text.warn", "Supprimer", deleteSelection, "delete"));
    } else if (dir) {
        parts.push(
            button("tonal", "Nouveau dossier", createFolder, "add"),
            button("text", "Ajouter des fichiers", addFiles, "file"));
    }

    if (view.page === "vaults" && !searching) {
        return bar.replaceChildren();
    }
    const { sort, descending } = order();
    parts.push(
        el("span.space"),
        !onPhotos() && !(isCleaning() && !searching) && button("text", items.length && !compact.matches ? "Trier" : SORTS[sort].label + " · " + SORTS[sort][descending ? "descending" : "ascending"],
            event => openSortMenu(event.currentTarget), "sort"),
        !compact.matches && !onPhotos() && !isCleaning() && !searching && iconButton(home.prefs.grid ? "Affichage liste" : "Affichage photo",
            home.prefs.grid ? "list" : "grid", toggleGrid),
        !compact.matches && iconButton("Actualiser (F5)", "refresh", refresh));
    bar.replaceChildren(...parts.flat().filter(Boolean));
    bar.querySelectorAll(".label").forEach(label => label.parentNode.title = label.textContent);
}

function openSortMenu(anchorElement) {
    const { left, bottom } = anchorElement.getBoundingClientRect();
    const { sort, descending, dirsFirst } = order();
    const mark = on => on ? "●" : "";
    openMenu(left, bottom + 4, [
        ...Object.entries(SORTS).map(([key, value]) => [value.label, "sort", () => setOrder({ sort: key }), mark(sort === key)]),
        "-",
        ...["ascending", "descending"].map(direction => [
            SORTS[sort][direction][0].toUpperCase() + SORTS[sort][direction].slice(1), "arrow",
            () => setOrder({ descending: direction === "descending" }), mark(descending === (direction === "descending"))]),
        "-",
        ["Dossiers d'abord", "folder", () => setOrder({ dirsFirst: !dirsFirst }), mark(dirsFirst)],
        ["Afficher les fichiers cachés", "eye", toggleHidden, mark(home.prefs.hidden)],
    ]);
}

function toggleHidden() {
    savePrefs({ hidden: !home.prefs.hidden });
    if (searching) {
        return findFiles();
    }
    onPhotos() ? load(true) : render();
}

function headCell(className, label, sorts) {
    const { sort, descending } = order();
    const active = sorts.includes(sort);
    return el("button" + className + (active && !descending ? ".up" : ""), {
        type: "button",
        title: "Trier",
        onclick: () => active ? setOrder({ descending: !descending }) : setOrder({ sort: sorts[0] }),
    }, label, active && icon("arrow"));
}

function hints() {
    const cards = [];
    const clouds = home.places.filter(p => p.kind === "cloud");

    if (home.broken) {
        cards.push(el("div.card.bad", {}, el("p", {}, home.broken),
            button("", "Repartir de zéro", resetConfig)));
    }
    for (const failure of listing.failures) {
        cards.push(el("div.card.bad", {}, el("p", {}, (failure.name ? failure.name + " : " : "") + failure.message),
            button("", "Réessayer", refresh)));
    }
    if (home.broken || searching) {
        return cards;
    }
    if (view.page === "all" && !clouds.length) {
        cards.push(el("div.card", {}, el("p", {}, "Aucun cloud connecté. Connectez un cloud, ou reprenez les connexions de " + otherDevice() + "."),
            button("", onPhone() ? "Importer du PC" : "Importer du téléphone", importConfig), button("", "Ajouter un cloud", () => go({ page: "settings" }))));
    } else if (view.page === "all" && !home.common.active && !home.prefs.commonHintHidden) {
        cards.push(el("div.card", {}, el("p", {}, "Créez un dossier chiffré copié dans tous vos clouds : le dossier commun."),
            button("", "Masquer", () => {
                savePrefs({ commonHintHidden: true });
                render();
            }), button("", "Créer", setupCommon)));
    }
    if (view.page === "vaults") {
        cards.push(el("div.card", {}, el("p", {}, clouds.length
            ? "Vous n'avez pas encore de dossier chiffré. Le dossier commun est chiffré et copié dans tous vos clouds."
            : "Connectez d'abord un cloud. Vous pourrez ensuite y créer un dossier chiffré."),
            clouds.length ? button("", "Créer", setupCommon) : button("", "Ajouter un cloud", () => go({ page: "settings" }))));
    }
    if (["all", "photos"].includes(view.page) && onPhone() && !home.prefs.accessHintHidden && !home.places.some(isDevicePlace)) {
        cards.push(el("div.card", {}, el("p", {}, "MesDrives peut aussi montrer les fichiers de votre téléphone. Vous choisissez : tout, ou certains dossiers."),
            button("", "Masquer", () => {
                savePrefs({ accessHintHidden: true });
                render();
            }), button("", "Choisir", accessDialog)));
    }
    cards.push(...[backupHint(), offlineHint(), photoHint(), albumHint(), cleanHint(), trashHint()].filter(Boolean));
    if (view.page === "common") {
        const [text, bad] = commonSummary();
        cards.push(el("div.card" + (bad ? ".bad" : ""), { id: "common-card" }, icon("sync"), el("p", {}, text),
            button("", "Détails", showCommon)));
    }
    return cards;
}

const showsOrigin = () => searching || ["all", "favorites", "offline", "large", "doubles", "trash"].includes(view.page);

function originCell(item) {
    if (item.isPlace) {
        const kinds = { common: "Dans tous vos clouds", vault: "Dossier chiffré" };
        return el("span.origin." + originClass(item.place), {}, el("b", {}, kinds[item.place.kind] ?? (onPhone() ? "Téléphone" : "Ce PC")));
    }
    const place = item.place.name ? item.place : placeOf(item.id);
    const path = item.parent.slice(place?.id.length ?? 0).replace(/^\//, "");
    const text = place?.name ?? "";
    return el("span.origin." + originClass(place), { title: [text, path].filter(Boolean).join(" / ") },
        el("b", {}, text), path && " " + path);
}

function itemIcon(item) {
    if (item.isPlace) {
        return placeIcon(item.place);
    }
    return item.dir ? "folder" : isImage(item) ? "image" : isVideo(item) ? "video" : "file";
}

// Loading a thumbnail again would let it flicker, so the elements are reused.
const thumbnails = new Map();

function thumbnail(item, path = "/thumbnail") {
    const key = path + "?" + item.id + "?" + item.modified;
    let image = thumbnails.get(key);
    if (!image) {
        image = el("img", { alt: "", loading: "lazy", draggable: false });
        image.onerror = () => {
            image.failed = true;
            image.replaceWith(icon(itemIcon(item)));
        };
        image.src = path + "?v=" + item.modified + "&id=" + encodeURIComponent(item.id);
    }
    // The ones that weren't needed for the longest time come first.
    thumbnails.delete(key);
    thumbnails.set(key, image);
    if (thumbnails.size > 1000) {
        thumbnails.delete(thumbnails.keys().next().value);
    }
    return image.failed ? icon(itemIcon(item)) : image;
}

const videoBadge = item => isVideo(item) && el("span.play", { title: "Vidéo" }, icon("play"));

const rowIcon = item => el("span.thumb", {},
    hasThumbnail(item) && !item.missing ? thumbnail(item) : icon(itemIcon(item)),
    isFavorite(item) && el("span.star", { title: "Favori" }, icon("star")),
    offlineBadge(item));

// There is no space for columns on small screens.
function compactRow(item, index, date) {
    const details = item.missing ? "Introuvable" : item.note ? item.note
        : [!item.dir && formatSize(item.size), date > 0 && dateFormat.format(date)].filter(Boolean).join(" · ");
    return el("div.row" + (clipboard?.move && clipboard.items.includes(item.id) ? ".cut" : ""), {
        role: "row",
        "data-index": index,
        "data-drop": item.dir ? item.id : undefined,
        "aria-selected": String(selection.has(item.id)),
        draggable: !item.isPlace && !touch.matches,
    },
    rowIcon(item),
    el("span.lines", {},
        el("span.name" + (item.hidden ? ".hidden-file" : ""), {}, item.name),
        showsOrigin() ? el("span.detail", {}, originCell(item), !searching && details && el("span.date", {}, details)) : details && el("span.date", {}, details),
        searching && details && el("span.date", {}, details),
        item.snippet && snippetText(item.snippet)));
}

function rowFor(item, index) {
    const date = item.isPlace ? 0 : dateOf(item);
    if (compact.matches) {
        return compactRow(item, index, date);
    }
    return el("div.row" + (clipboard?.move && clipboard.items.includes(item.id) ? ".cut" : "") + (item.id === anchor ? ".focus" : ""), {
        role: "row",
        "data-index": index,
        "data-drop": item.dir ? item.id : undefined,
        "aria-selected": String(selection.has(item.id)),
        draggable: !item.isPlace && !touch.matches,
    },
    rowIcon(item),
    el("span.name" + (item.hidden ? ".hidden-file" : ""), { title: item.name }, item.name, item.snippet && snippetText(item.snippet)),
    showsOrigin() && originCell(item),
    el("span.date", { title: date > 0 ? timeFormat.format(date) : "" }, item.missing ? "Introuvable" : item.note ? item.note : date > 0 ? dateFormat.format(date) : ""),
    el("span.size", {}, item.dir ? "" : formatSize(item.size)));
}

function cellFor(item, index) {
    const picture = home.device.pictures ? hasThumbnail(item) : isImage(item);
    const cell = el("div.row.cell" + (clipboard?.move && clipboard.items.includes(item.id) ? ".cut" : "") + (item.id === anchor && !compact.matches ? ".focus" : ""), {
        role: "gridcell",
        title: item.name,
        "data-index": index,
        "data-drop": item.dir ? item.id : undefined,
        "aria-selected": String(selection.has(item.id)),
        "aria-label": item.name,
        draggable: !item.isPlace && !touch.matches,
    },
    el("span.picture", {}, picture && !item.missing ? thumbnail(item, "/photo") : icon(itemIcon(item)),
        isFavorite(item) && el("span.star", { title: "Favori" }, icon("star")), offlineBadge(item), unsavedBadge(item), videoBadge(item)),
    !onPhotos() && el("span.name" + (item.hidden ? ".hidden-file" : ""), {}, item.name));
    return onPhotos() ? [...photoHeadings(index), cell] : cell;
}

// Creating everything at once would be slow for many files.
const isLimited = () => compact.matches || isGrid();
const elementsFor = (items, start) => items.flatMap((item, i) => {
    if (isGrid()) {
        return cellFor(item, start + i);
    }
    const isFirst = item.isContent && !shown[start + i - 1]?.isContent;
    return [isFirst && el("h2.month", {}, "Dans le contenu"), doubleHeading(start + i), rowFor(item, start + i)].filter(Boolean);
});

function renderFiles() {
    const content = $("content");
    const scroll = content.scrollTop;
    shown = onPhotos() ? arrangedPhotos().items : !searching && (isCleaning() || view.page === "trash") ? listing.items : !searching ? sortItems(listing.items)
        : [...sortItems(listing.items.filter(item => !item.isContent)), ...sortItems(listing.items.filter(item => item.isContent))];

    const parts = hints();
    if (shown.length && isGrid()) {
        parts.push(el("div.table.grid" + (onPhotos() ? ".photos." + photoView().period : ""), { role: "grid" }, elementsFor(shown.slice(0, rowLimit), 0)));
    } else if (shown.length) {
        parts.push(el("div.table" + (showsOrigin() ? ".with-origin" : ""), { role: "grid" },
            !compact.matches && !(isCleaning() && !searching) && !isTrash() && el("div.row.head", {}, el("span"),
                headCell("", "Nom", ["name"]),
                showsOrigin() && el("span"),
                headCell("", order().sort === "created" ? "Création" : "Modification", order().sort === "created" ? ["created"] : ["modified"]),
                headCell(".size", "Taille", ["size"])),
            elementsFor(compact.matches ? shown.slice(0, rowLimit) : shown, 0)));
    }
    if (listing.loading) {
        parts.push(el("div.empty", {}, el("div.waiting", {}, el("span.spinner"), searching ? "Recherche en cours…" : isTrash() ? "Chargement…" : onPhotos() ? "Recherche des photos et des vidéos…" : isCleaning() ? cleanProgress()
            : listing.onlyKept ? "Le cloud tarde à répondre. En attendant, seuls les fichiers gardés hors connexion sont affichés." : "Chargement…")));
    } else if (!shown.length && (searching || view.page !== "vaults") && !(view.page === "common" && !currentDir())) {
        parts.push(onPhotos() ? noPhotos() : el("div.empty", {}, !searching ? listing.failures.length ? "" : view.page === "favorites"
            ? "Aucun favori. " + (compact.matches ? "Appuyez longuement sur un fichier ou un dossier, puis sur les trois points"
                : "Faites un clic droit sur un fichier ou un dossier") + " : « Ajouter aux favoris »."
            : view.page === "offline" ? "Aucun fichier n'est gardé hors connexion." : isCleaning() ? nothingToClean()
            : view.page === "trash" ? "La corbeille est vide." : "Ce dossier est vide."
            : searching.query ? "Aucun fichier trouvé." : "Tapez une partie du nom. Les accents et les majuscules ne comptent pas."));
    }
    if (searching?.omitted > 0) {
        parts.push(el("p.empty", {}, plural(searching.omitted, "%d autre résultat n'est pas affiché. Précisez votre recherche.",
            "%d autres résultats ne sont pas affichés. Précisez votre recherche.")));
    }
    if (searching?.contentsTotal > searching?.contents?.length) {
        parts.push(el("p.empty", {}, "Seuls les " + searching.contents.length + " documents les plus récents qui contiennent ces mots sont affichés."));
    }
    parts.push(...[contentHint()].filter(Boolean));
    content.classList.toggle("droppable", !!currentDir());
    content.replaceChildren(...parts);
    content.scrollTop = scroll;
}

function showMoreRows() {
    const table = $("content").querySelector(".table");
    if (table && isLimited() && rowLimit < shown.length) {
        table.append(...elementsFor(shown.slice(rowLimit, rowLimit + ROWS_AT_ONCE), rowLimit));
        rowLimit += ROWS_AT_ONCE;
    }
}

function updateSelection() {
    for (const row of $("content").querySelectorAll(".row[data-index]")) {
        const item = shown[row.dataset.index];
        row.setAttribute("aria-selected", String(selection.has(item.id)));
        row.classList.toggle("focus", item.id === anchor && !compact.matches);
    }
    updatePhotoHeadings();
    renderTop();
    renderToolbar();
}

// Selection.

// Search results can contain a folder and also what is in it.
function selectedItems() {
    const items = shown.filter(item => selection.has(item.id) && !item.isPlace);
    const dirs = items.filter(item => item.dir);
    return items.filter(item => !dirs.some(dir => inside(item.id, dir.id)));
}

function select(index, { toggle = false, range = false } = {}) {
    const item = shown[index];
    if (!item) {
        return;
    }
    const start = shown.findIndex(other => other.id === anchor);
    if (range && start >= 0) {
        if (!toggle) {
            selection.clear();
        }
        for (let i = Math.min(start, index); i <= Math.max(start, index); i++) {
            selection.add(shown[i].id);
        }
        updateSelection();
        return;
    }
    if (toggle) {
        selection.has(item.id) ? selection.delete(item.id) : selection.add(item.id);
    } else {
        selection = new Set([item.id]);
    }
    anchor = item.id;
    updateSelection();
}

function selectAll() {
    selection = new Set(shown.filter(item => !item.isPlace).map(item => item.id));
    updateSelection();
}

function clearSelection() {
    selection.clear();
    anchor = null;
    updateSelection();
}

// Actions.

async function attempt(block) {
    try {
        return await block();
    } catch (error) {
        toast(error.message, 8000);
    }
}

async function openItem(item, options = {}) {
    if (item.missing) {
        if (await confirmDialog("Favori introuvable", ["« " + item.name + " » a été supprimé, déplacé ou renommé en dehors de MesDrives."], "Retirer des favoris", false)) {
            await setFavorites([item], false);
        }
        return;
    }
    if (isTrash()) {
        return toast("Pour l'ouvrir, restaurez-le d'abord.");
    }
    if (item.dir) {
        return go({ page: "dir", id: item.id });
    }
    const waiting = isLocal(item.id) || onPhone() ? null : toast("Ouverture de « " + item.name + " »…", 0);
    try {
        let result = await call("open", { id: item.id, ...options });
        if (result?.program) {
            waiting?.remove();
            if (await confirmDialog("Lancer ce programme ?", ["« " + item.name + " » n'est pas un simple document : il peut modifier votre PC. Ne l'ouvrez que si vous savez d'où il vient."], "Lancer")) {
                await openItem(item, { ...options, confirmed: true });
            }
        } else if (result?.offline) {
            toast("Le cloud ne répond pas : voici la copie gardée sur " + thisDevice() + ". Vos changements n'y seront pas enregistrés.", 8000);
        } else if (result?.readOnly) {
            toast("Document Google ouvert en copie : les changements ne seront pas renvoyés dans le cloud.", 8000);
        }
    } catch (error) {
        toast(error.message, 8000);
    } finally {
        waiting?.remove();
    }
}

// What the swipe in the viewer goes through.
const isShowable = item => isImage(item) || isVideo(item) && onPhotos();

async function preview(first) {
    if (first.missing) {
        return openItem(first);
    }
    const dialog = new Dialog(".viewer");
    const images = shown.filter(isShowable);
    const fromTrash = isTrash();
    const frame = el("div.frame");
    dialog.element.append(frame);
    let current = null;

    const step = offset => {
        const next = images[images.findIndex(item => item.id === current.id) + offset];
        next && isShowable(current) && show(next);
        return !!next;
    };
    // Show the next one after this one is gone.
    const leave = item => {
        const index = images.findIndex(other => other.id === item.id);
        index >= 0 && images.splice(index, 1);
        const next = index >= 0 && (images[index] ?? images[index - 1]);
        next ? show(next) : dialog.close();
    };
    const actions = item => [
        fromTrash && ["Restaurer", "undo", async () => await restoreTrash([item]) && leave(item)],
        fromTrash && ["Supprimer", "delete", async () => await emptyTrash([item]) && leave(item)],
        !fromTrash && onPhone() && ["Partager", "share", () => shareItems([item])],
        !fromTrash && ["Favori", "star", async () => {
            await setFavorites([item], !isFavorite(item));
            current === item && bar.replaceWith(bar = actionBar(item));
        }, isFavorite(item)],
        !fromTrash && onPhotos() && ["Album", "album", () => addToAlbum([item])],
        !fromTrash && ["Supprimer", "delete", async () => await deleteItems([item]) && leave(item)],
    ].filter(Boolean);
    const actionBar = item => el("footer", {}, actions(item).map(([label, iconName, action, pressed]) =>
        el("button.tab" + (pressed ? ".marked" : ""), { type: "button", onclick: action, "aria-pressed": pressed === undefined ? undefined : String(pressed) },
            icon(iconName), el("span", {}, label))));
    let bar = null;

    const show = async item => {
        current = item;
        const openWith = () => {
            dialog.close();
            openItem(item, { choose: onPhone() });
        };
        const time = onPhotos() ? photoTime(item) : item.modified;
        const header = el("header", {},
            iconButton("Fermer", compact.matches ? "back" : "close", () => dialog.close()),
            el("h1", {}, el("span", {}, item.name), el("span.soft", {}, [time > 0 && timeFormat.format(time), formatSize(item.size), placeOf(item.id)?.name].filter(Boolean).join(" · "))),
            !fromTrash && (compact.matches ? iconButton("Ouvrir avec…", "open", openWith) : button("text", "Ouvrir avec…", openWith, "open")));
        bar = actionBar(item);
        const fill = content => current === item && dialog.element.isConnected && frame.replaceChildren(header, content, bar);
        fill(el("div.empty", {}, "Chargement…"));

        if (isVideo(item)) {
            // Other apps are better at playing videos.
            const play = el("button.main.play", { type: "button", "aria-label": "Lire la vidéo", title: "Lire la vidéo", onclick: () => openItem(item) }, icon("play"));
            const showVideo = picture => fill(el("div.video", {}, zoomable(picture, step), !fromTrash && play));
            showVideo(el("span.no-picture", {}, icon("video")));
            if (hasThumbnail(item)) {
                const image = el("img", { alt: item.name, draggable: false });
                image.onload = () => showVideo(image);
                image.src = "/photo?id=" + encodeURIComponent(item.id);
            }
        } else if (isImage(item)) {
            const image = el("img", { alt: item.name, draggable: false });
            image.onload = () => fill(zoomable(image, step));
            image.onerror = () => fill(zoomable(el("div.empty", {}, "Cette image ne peut pas être affichée ici."), step));
            image.src = "/image?id=" + encodeURIComponent(item.id);
        } else {
            try {
                fill(el("pre", {}, (await call("text", { id: item.id })).text));
            } catch (error) {
                fill(el("div.empty", {}, error.message));
            }
        }
    };
    dialog.element.addEventListener("keydown", event => {
        const offset = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
        if (event.target.closest("dialog") !== dialog.element) {
            return;
        }
        offset && step(offset);
        event.key === "Delete" && deleteCurrent();
    });
    const deleteCurrent = () => actions(current).at(-1)[2]();
    show(first);
}

// Zoom with two fingers or by tapping twice, and swipe to the next image.
function zoomable(image, step) {
    const stage = el("div.stage", {}, image);
    const pointers = new Map();
    let [scale, x, y] = [1, 0, 0];
    let [moved, lastTap] = [0, 0];

    const apply = () => {
        const limit = size => size * (scale - 1) / 2;
        if (scale > 1) {
            x = Math.max(-limit(stage.clientWidth), Math.min(limit(stage.clientWidth), x));
            y = Math.max(-limit(stage.clientHeight), Math.min(limit(stage.clientHeight), y));
        } else {
            y = 0;
        }
        image.style.transform = "translate(" + x + "px, " + y + "px) scale(" + scale + ")";
    };
    // The point below the fingers stays where it is.
    const zoom = (factor, centerX, centerY) => {
        const { left, top, width, height } = stage.getBoundingClientRect();
        const next = Math.max(1, Math.min(8, scale * factor));
        const [cx, cy] = [centerX - left - width / 2, centerY - top - height / 2];
        x = cx - (cx - x) * next / scale;
        y = cy - (cy - y) * next / scale;
        scale = next;
        if (scale === 1) {
            x = 0;
        }
        apply();
    };
    const distance = ([a, b]) => Math.hypot(a.x - b.x, a.y - b.y);

    stage.addEventListener("pointerdown", event => {
        stage.setPointerCapture(event.pointerId);
        pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
        if (pointers.size === 1) {
            moved = 0;
        }
    });
    stage.addEventListener("pointermove", event => {
        const old = pointers.get(event.pointerId);
        if (!old) {
            return;
        }
        const before = pointers.size === 2 && distance([...pointers.values()]);
        const [dx, dy] = [event.clientX - old.x, event.clientY - old.y];
        moved += Math.abs(dx) + Math.abs(dy);
        Object.assign(old, { x: event.clientX, y: event.clientY });
        if (before) {
            const [a, b] = pointers.values();
            zoom(distance([a, b]) / before, (a.x + b.x) / 2, (a.y + b.y) / 2);
        } else if (pointers.size === 1) {
            x += dx;
            y += dy;
            apply();
        }
    });
    const end = event => {
        if (!pointers.delete(event.pointerId) || pointers.size) {
            return;
        }
        if (moved < 10 && event.type === "pointerup") {
            const now = event.timeStamp;
            if (now - lastTap < 300) {
                zoom(scale > 1 ? 1 / scale : 2.5, event.clientX, event.clientY);
                lastTap = 0;
            } else {
                lastTap = now;
            }
        }
        if (scale === 1) {
            const swiped = Math.abs(x) > Math.min(120, stage.clientWidth / 5) && step(x < 0 ? 1 : -1);
            if (!swiped) {
                x = 0;
                apply();
            }
        }
    };
    stage.addEventListener("pointerup", end);
    stage.addEventListener("pointercancel", end);
    stage.addEventListener("wheel", event => {
        event.preventDefault();
        zoom(event.deltaY < 0 ? 1.2 : 1 / 1.2, event.clientX, event.clientY);
    });
    return stage;
}

function nameDialog(title, value, action, isDir, dir = currentDir()) {
    const dialog = new Dialog();
    const name = field("Nom", { value });
    dialog.show(title, name.element, [
        button("text", "Annuler", () => dialog.close()),
        button("main", action === "create" ? "Créer" : "Renommer", () => dialog.run(async () => {
            const text = name.input.value.trim();
            if (text !== value) {
                await (action === "create" ? call("mkdir", { id: dir, name: text }) : action(text));
            }
            dialog.close(text);
        })),
    ]);
    // Keep the extension when typing a new name.
    const dot = isDir ? -1 : value.lastIndexOf(".");
    name.input.setSelectionRange(0, dot > 0 ? dot : value.length);
    return dialog.done;
}

// Where to add something. Only pages without a folder have to ask.
async function addTarget(title) {
    return currentDir() ?? await chooseFolder(title, "Choisir ce dossier", { start: null, canCreate: true });
}

// Show the folder that something is added to.
function showDir(dir) {
    dir === currentDir() ? load() : go({ page: "dir", id: dir });
}

async function createFolder() {
    const dir = await addTarget("Où créer le dossier ?");
    if (dir && await nameDialog("Nouveau dossier", "", "create", true, dir)) {
        showDir(dir);
    }
}

function openAddMenu() {
    clearSelection();
    if (!commonPlace() && !home.places.length) {
        return toast("Ajoutez d'abord un cloud dans les paramètres.");
    }
    openMenu(0, 0, [
        onPhone() && ["Scanner un document", "camera", async () => scanDocument(await addTarget("Où enregistrer le document ?"))],
        ["Ajouter des fichiers", "file", addFiles],
        ["Nouveau dossier", "folder", createFolder],
    ]);
}

async function renameSelection() {
    const [item] = selectedItems();
    if (!item) {
        return;
    }
    const name = await nameDialog("Renommer", item.name, name => call("rename", { id: item.id, name }), item.dir);
    if (name && name !== item.name) {
        photos = null;
        await changed();
    }
}

// Search results are only loaded once, so they have to be loaded again.
async function changed() {
    selection.clear();
    if (photos) {
        photos.time = 0;
    }
    if (home.favorites.length || home.offline.length) {
        // They may have another name now or be gone.
        await attempt(refreshHome);
    }
    if (searching) {
        await startSearch(searching.everywhere);
    } else {
        await load();
    }
}

// What happens to these files when they are deleted.
const deletionLines = (items, forever) => [
    items.some(item => isLocal(item.id)) && (!onPhone()
        ? "Les fichiers du PC vont dans la Corbeille de Windows. Une clé USB ou un disque réseau n'en a pas : la suppression y est définitive."
        : forever ? "Les fichiers du téléphone sont supprimés définitivement."
            : "Les fichiers du téléphone restent 30 jours dans la corbeille de MesDrives, dans les paramètres."),
    items.some(item => !isLocal(item.id)) && "Selon le cloud, ses fichiers vont dans sa corbeille ou sont supprimés définitivement.",
    home.common.files && items.some(item => inside(item.id, home.common.files))
        && "Ils seront aussi supprimés des copies du dossier commun. Ils y restent 30 jours dans « Corbeille ».",
].filter(Boolean);

// The part of the dialog that depends on what was chosen.
function deletionDetails(more = () => []) {
    const element = el("div.paragraphs");
    const details = { element, items: [], forever: false };
    const keep = el("label.check", {},
        el("input", { type: "checkbox", onchange: event => {
            details.forever = event.target.checked;
            details.show();
        } }), el("span", {}, "Supprimer définitivement", el("p.soft.small", {}, "Sans passer par la corbeille. La place est libérée tout de suite.")));
    details.show = () => element.replaceChildren(
        ...[...deletionLines(details.items, details.forever), ...more()].map(line => el("p", {}, line)),
        ...onPhone() && details.items.some(item => isLocal(item.id)) ? [keep] : []);
    return details;
}

// These return { items, forever }, or nothing.
async function confirmPhotoDeletion(items) {
    const others = otherCopies(items);
    const unsaved = hasClouds() ? items.filter(item => !isSaved(item)) : [];
    // More copies may exist there.
    const incomplete = !knowsSaved() || photos.failures.length > 0;
    const details = deletionDetails(() => [
        unsaved.length > 0 && "Attention : " + (incomplete ? "aucune copie n'a été trouvée dans vos clouds pour " + countPhotos(unsaved) + "."
            : countPhotos(unsaved) + plural(unsaved.length, " n'est pas sauvegardée dans un cloud.", " ne sont pas sauvegardées dans un cloud.")),
        incomplete && "Tous vos clouds n'ont pas encore répondu. Il peut y rester des copies.",
    ].filter(Boolean));
    details.items = items;
    const option = (value, label, helper) => el("label.check.choice", {},
        el("input", { type: "radio", name: "where", checked: value === details.items, onchange: () => {
            details.items = value;
            details.show();
        } }),
        el("span", {}, label, el("p.soft.small", {}, helper)));
    details.show();

    const dialog = new Dialog();
    dialog.show("Supprimer " + countPhotos(items) + " ?", [
        items.length === 1 && el("p", {}, "« " + items[0].name + " »"),
        others.length > 0 && option(items, "Seulement " + whereText(items),
            plural(others.length, "La copie reste ", "Les copies restent ") + whereText(others) + "."),
        others.length > 0 && option([...items, ...others], "Partout", "Supprimer " + whereText([...items, ...others]) + "."),
        details.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("danger", "Supprimer", () => dialog.close(details)),
    ]);
    return await dialog.done;
}

async function confirmDeletion(items) {
    const lines = [items.length === 1 ? "« " + items[0].name + " »" : null];
    if (view.page === "favorites" && !searching) {
        lines.push("Cela supprime vraiment " + plural(items.length, "l'élément", "les éléments")
            + ", pas seulement le favori. Pour garder " + plural(items.length, "l'élément", "les éléments") + ", choisissez plutôt « Retirer des favoris ».");
    }
    if (view.page === "offline" && !searching) {
        lines.push("Cela supprime vraiment " + plural(items.length, "l'élément", "les éléments")
            + " du cloud. Pour retirer seulement la copie de " + thisDevice() + ", choisissez plutôt « Ne plus garder hors connexion ».");
    }
    if (!searching) {
        lines.push(doubleWarning(items));
    }
    const details = deletionDetails();
    details.items = items;
    details.show();
    const dialog = new Dialog();
    dialog.show(plural(items.length, "Supprimer %d élément ?", "Supprimer %d éléments ?"), [
        ...lines.filter(Boolean).map(line => el("p", {}, line)), details.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("danger", "Supprimer", () => dialog.close(details)),
    ]);
    return await dialog.done;
}

async function deleteSelection() {
    const items = selectedItems();
    if (!items.length) {
        return;
    }
    isTrash() ? await emptyTrash(items) : await deleteItems(items);
}

// Returns whether everything was deleted.
async function deleteItems(selected) {
    const choice = onPhotos() ? await confirmPhotoDeletion(selected) : await confirmDeletion(selected);
    if (!choice) {
        return false;
    }
    const { items, forever } = choice;

    const waiting = toast("Suppression…", 0);
    const result = await attempt(() => call("delete", { ids: items.map(item => item.id), forever }));
    waiting.remove();
    if (result && !result.failures.length) {
        forgetItems(items);
        if (result.trashed.length) {
            toast(plural(result.trashed.length, "Mis dans la corbeille.", "%d éléments mis dans la corbeille."), 8000, ["Annuler", async () => {
                await attempt(async () => showFailures("Certains fichiers n'ont pas été restaurés", await call("trash.restore", { keys: result.trashed })));
                await changed();
            }]);
        }
    }
    if (result && !result.failures.length && (onPhotos() || isCleaning() && !searching)) {
        // Searching everywhere again would take long.
        selection.clear();
        if (home.favorites.length) {
            await attempt(refreshHome);
        }
        onPhotos() ? showPhotos() : showClean();
    } else {
        await changed();
    }
    result && showFailures("Certains fichiers n'ont pas été supprimés", result.failures);
    return !!result && !result.failures.length;
}

// Remove what was deleted from the results of searches that took long.
function forgetItems(items) {
    const deleted = new Set(items.map(item => item.id));
    const dirs = items.filter(item => item.dir);
    const isThere = item => !deleted.has(item.id) && !dirs.some(dir => inside(item.id, dir.id));
    if (photos) {
        photos.items = photos.items.filter(isThere);
    }
    forgetCleaned(isThere);
}

// Favorites.

const isFavorite = item => home.favorites.some(favorite => favorite.id === item.id);

function favoriteEntry(items) {
    const add = !items.every(isFavorite);
    return items.length > 0 && [add ? "Ajouter aux favoris" : "Retirer des favoris", "star", () => setFavorites(items, add)];
}

// The clouds and the places of the device are always visible anyway.
function favoriteDirEntry() {
    const dir = currentDir();
    if (!dir || isRoot(dir) || !placeOf(dir) || placeOf(dir).id === dir) {
        return null;
    }
    const item = { id: dir, dir: true };
    const add = !isFavorite(item);
    return [add ? "Ajouter ce dossier aux favoris" : "Retirer ce dossier des favoris", "star", () => setFavorites([item], add)];
}

async function setFavorites(items, add) {
    const added = items.filter(item => add !== isFavorite(item)).map(({ id, dir }) => ({ id, dir }));
    await attempt(async () => {
        home.favorites = await call("favorites.set", { items: added, add });
        toast(plural(added.length, add ? "Ajouté aux favoris." : "Retiré des favoris.", add ? "%d éléments ajoutés aux favoris." : "%d éléments retirés des favoris."));
    });
    selection.clear();
    if (view.page === "favorites" && !searching) {
        listing.items = listing.items.filter(isFavorite);
    }
    render();
}

function showFailures(title, failures) {
    if (!failures.length) {
        return;
    }
    const dialog = new Dialog();
    dialog.show(title, el("ul.plain", {}, failures.map(failure => el("li", {}, el("b", {}, failure.name), failure.name && " : ", failure.message))),
        [button("main", "Fermer", () => dialog.close())]);
}

// Copying and moving.

function copySelection(move) {
    const items = selectedItems();
    if (items.length) {
        clipboard = { items: items.map(item => item.id), move };
        selection.clear();
        render();
    }
}

function paste() {
    if (clipboard && currentDir()) {
        const { items, move } = clipboard;
        transfer(items, currentDir(), move).then(started => {
            if (started) {
                clipboard = null;
                render();
            }
        });
    }
}

async function transfer(sources, target, move) {
    return attempt(async () => {
        const count = await call("conflicts", { sources, target, move });
        const same = sources.some(source => parentOf(source) === target);
        let conflict = "both";
        if (count && !same) {
            conflict = await conflictDialog(count);
            if (!conflict) {
                return false;
            }
        }
        await call("transfer", { sources, target, move, conflict });
        return true;
    });
}

async function conflictDialog(count) {
    const dialog = new Dialog();
    let choice = "both";
    const option = (value, label, helper) => el("label.check.choice", {},
        el("input", { type: "radio", name: "conflict", checked: value === choice, onchange: () => choice = value }),
        el("span", {}, label, helper && el("p.soft.small", {}, helper)));
    dialog.show("Fichiers déjà présents", [
        el("p", {}, plural(count, "%d élément porte un nom qui existe déjà dans ce dossier. Que faire ?",
            "%d éléments portent un nom qui existe déjà dans ce dossier. Que faire ?")),
        option("both", "Garder les deux", "Les nouveaux reçoivent un numéro."),
        option("skip", "Garder ceux déjà présents"),
        option("replace", "Remplacer", "Les fichiers déjà présents sont perdus."),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Continuer", () => dialog.close(choice)),
    ]);
    return dialog.done;
}

async function addFiles() {
    const target = await addTarget("Où ajouter les fichiers ?");
    const files = target && await attempt(() => call("pick"));
    if (files?.length) {
        target !== currentDir() && showDir(target);
        transfer(files, target, false);
    }
}

async function downloadSelection() {
    const sources = selectedItems().filter(item => !isLocal(item.id)).map(item => item.id);
    const save = async target => {
        clearSelection();
        if (await transfer(sources, target, false)) {
            toast("Enregistrement dans « " + (placeOf(target)?.id === target ? placeOf(target).name : target.split("/").at(-1)) + " »…");
        }
    };
    const phone = home.places.find(p => p.kind === "phone");
    const folders = home.places.filter(p => p.kind === "folder");
    if (phone) {
        const target = childOf(phone.id, "Download");
        // It normally exists.
        await call("mkdir", { id: phone.id, name: "Download" }).catch(() => {});
        return save(target);
    } else if (onPhone() && folders.length > 1) {
        return openMenu(0, 0, folders.map(p => [p.name, "folder", () => save(p.id)]));
    }
    const downloads = home.places.find(p => p.type === "downloads") ?? folders[0];
    if (downloads) {
        return save(downloads.id);
    } else if (onPhone()) {
        toast("Choisissez d'abord où enregistrer vos fichiers.");
        return accessDialog();
    }
    toast("Le dossier Téléchargements est introuvable.");
}

let progress = null;

function renderBottom() {
    const bars = [];
    if (progress) {
        const p = progress.progress;
        const value = p.totalBytes > 0 ? p.bytes / p.totalBytes : p.totalFiles > 0 ? p.files / p.totalFiles : 0;
        bars.push(el("div", {},
            el("div.grow", {},
                el("p", {}, el("b", {}, progress.move ? "Déplacement" : "Copie"), p.name && " · " + p.name),
                el("progress", { max: 1, value: Math.min(1, value) })),
            el("span.soft.small", {}, plural(p.totalFiles, p.files + " fichier sur %d", p.files + " fichiers sur %d")
                + " · " + (formatSize(p.bytes) || "0 octet") + " sur " + (formatSize(p.totalBytes) || "0 octet")
                + (progress.queued ? plural(progress.queued, " · puis %d autre", " · puis %d autres") : "")),
            button("text", "Annuler", () => attempt(() => call("cancel")))));
    }
    if (clipboard) {
        const count = clipboard.items.length;
        bars.push(el("div", {},
            el("div.grow", {}, el("p", {}, plural(count, clipboard.move ? "%d élément à déplacer" : "%d élément à copier",
                clipboard.move ? "%d éléments à déplacer" : "%d éléments à copier"),
            !currentDir() && el("span.soft", {}, " · Ouvrez le dossier de destination."))),
            button("text", "Annuler", () => {
                clipboard = null;
                render();
            }),
            button("main", "Coller ici", paste)));
        bars.at(-1).lastChild.disabled = !currentDir();
    }
    $("bottom").replaceChildren(...bars);
}

async function transferred({ move, result, changed, queued }) {
    if (!queued) {
        progress = null;
    }
    renderBottom();
    showFailures("Certains fichiers n'ont pas été transférés", result.failures);
    if (result.cancelled) {
        toast("Transfert annulé. Les fichiers déjà transférés sont conservés.");
    } else if (!result.failures.length) {
        toast(result.files === 0 && result.skipped > 0
            ? plural(result.skipped, "%d fichier déjà présent, rien n'a été copié.", "%d fichiers déjà présents, rien n'a été copié.")
            : move ? "Déplacement terminé." : "Copie terminée.");
    }

    if (photos) {
        photos.time = 0;
    }
    if (move && (home.favorites.length || home.offline.length)) {
        await attempt(refreshHome);
    }
    const dir = currentDir();
    if (onPhotos() ? !queued : searching || ["favorites", "offline"].includes(view.page) ? move : view.page === "all" ? changed.some(id => isRoot(id) || placeOf(id)?.id === id) : changed.includes(dir)) {
        searching ? startSearch(searching.everywhere) : load();
    }
}

// Searching.

let searchTimer = 0;
let contentsTimer = 0;

// Whole drives would take too long. They can still be searched when they are open.
const searchPlaces = () => [home.common.files, ...home.places.filter(p => p.kind !== "drive" || p.open).map(p => p.id)].filter(Boolean);

// What was found and what went wrong, with the places instead of their IDs.
function withPlaces(result) {
    const places = new Map([commonPlace(), ...home.places].filter(Boolean).map(p => [p.id, p]));
    return {
        items: result.items.map(item => ({ ...item, place: places.get(item.place) ?? { id: item.place } })),
        failures: result.failures.map(f => ({ ...f, name: places.get(f.name)?.name ?? "" })),
    };
}

async function startSearch(everywhere) {
    const all = !searchDir();
    const query = $("query").value;
    searching = { query, everywhere: everywhere || all, canChoose: !all, omitted: 0 };
    selection.clear();
    generation++;
    created = { dates: new Map(), dirs: new Set() };
    listing = { items: [], failures: [], loading: !!query.trim(), places: new Set() };
    const places = !searching.everywhere && searchDir() ? [searchDir()]
        : searchPlaces();
    searching.places = places;
    const own = searching;
    render();
    await attempt(() => call("search.start", { places }));
    if (own === searching) {
        findFiles();
        findContents();
    }
}

const searchDir = () => view.page === "common" ? home.common.files : view.page === "dir" ? view.id : null;

function queryChanged() {
    $("clear").hidden = !$("query").value;
    if (!searching) {
        if ($("query").value.trim()) {
            startSearch(false);
        }
        return;
    }
    searching.query = $("query").value;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(findFiles, 150);
    // The other timer is stopped whenever more files are known.
    clearTimeout(contentsTimer);
    contentsTimer = setTimeout(findContents, 150);
}

async function findFiles() {
    const own = searching;
    clearTimeout(searchTimer);
    if (!own) {
        return;
    }
    if (!own.query.trim()) {
        own.found = own.contents = null;
        listing = { items: [], failures: [], loading: false, places: new Set() };
        return render();
    }
    const query = own.query;
    const result = await attempt(() => call("search.find", { query, hidden: !!home.prefs.hidden }));
    if (!result || own !== searching || query !== own.query) {
        return;
    }
    own.found = { ...withPlaces(result), loading: result.loading };
    own.omitted = result.total - result.items.length;
    showFound();
    if (result.loading) {
        searchTimer = setTimeout(findFiles, 700);
    } else {
        loadCreated();
    }
}

function showFound() {
    const { found } = searching;
    if (found) {
        listing = { ...found, items: withContents(found.items), places: new Set() };
        render();
    }
}

function stopSearch(reload = true) {
    if (!searching) {
        return;
    }
    searching = null;
    clearTimeout(searchTimer);
    $("query").value = "";
    $("clear").hidden = true;
    call("search.stop").catch(() => {});
    if (reload) {
        go(view, false);
    }
}
