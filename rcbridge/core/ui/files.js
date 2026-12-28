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
const TEXTS = new Set(("bat c cfg cmd conf cpp cs css csv go h htm html ini java js json kt log md properties ps1 py " +
    "sh sql srt svg toml ts tsv txt vcf xml yaml yml").split(" "));
const FOLDER_ICONS = { desktop: "desktop", documents: "file", downloads: "download", pictures: "image", music: "music", videos: "video" };
// Asking the clouds for all creation dates would take too long.
const MAX_CREATED_DIRS = 50;

let home = { places: [], hidden: [], prefs: {}, common: { clouds: [] } };
// What is shown: { page: "common" | "all" | "dir" | "settings", id }.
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

function extension(name) {
    const index = name.lastIndexOf(".");
    return index > 0 ? name.slice(index + 1).toLowerCase() : "";
}

const isImage = item => !item.dir && IMAGES.has(extension(item.name));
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
        default: return FOLDER_ICONS[place.type] ?? "folder";
    }
}

const vaultCloud = place => place.wrapped?.split(":")[0];

function originClass(place) {
    if (!place || place.kind === "folder" || place.kind === "drive") {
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

function renderSidebar() {
    const entry = (label, iconName, target, className = "") => {
        const current = target.page === view.page && (target.page !== "dir" || target.id === view.id
            || (placeOf(view.id)?.id === target.id));
        const id = target.page === "common" ? home.common.files : target.id;
        return el("button.place" + className, {
            type: "button",
            onclick: () => go(target),
            title: label,
            "aria-current": current && "page",
            "data-drop": id,
        }, icon(iconName), el("span", {}, label));
    };
    const place = (p, className) => entry(p.name, placeIcon(p), { page: "dir", id: p.id }, className);

    const clouds = home.places.filter(p => p.kind === "cloud");
    const vaults = home.places.filter(p => p.kind === "vault");
    const orphans = vaults.filter(v => !clouds.some(c => c.name === vaultCloud(v)));

    $("sidebar").replaceChildren(
        ...[
            home.common.active && entry("Commun", "sync", { page: "common" }),
            entry("Tout", "folder", { page: "all" }),
            clouds.length + vaults.length > 0 && el("h2", {}, "Clouds"),
            clouds.flatMap(c => [place(c), ...vaults.filter(v => vaultCloud(v) === c.name).map(v => place(v, ".nested"))]),
            orphans.map(v => place(v)),
            el("h2", {}, "Ce PC"),
            home.places.filter(p => p.kind === "folder" || p.kind === "drive").map(p => place(p)),
            el("div.space"),
            entry("Paramètres", "settings", { page: "settings" }),
        ].flat().filter(Boolean));
}

function renderCrumbs() {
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
    }
    if (remember && (target.page !== view.page || target.id !== view.id)) {
        past.push({ ...view, scroll: $("content").scrollTop });
        past = past.slice(-100);
    }
    stopSearch(false);
    view = target;
    selection.clear();
    anchor = null;
    listing = { items: [], failures: [], loading: false, places: new Set() };
    render();
    load();
}

function goBack() {
    if (searching) {
        stopSearch();
    } else if (past.length) {
        go(past.pop(), false);
    }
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

    // The contents of the first ones are shown, while the other ones are shown
    // like folders.
    let opened = [];
    let places = [];
    if (view.page === "all") {
        opened = home.places.filter(p => p.kind === "cloud");
        places = [commonPlace(), ...home.places.filter(p => p.kind !== "cloud")].filter(Boolean);
    } else if (currentDir()) {
        const dir = currentDir();
        opened = [{ id: dir }];
        places = home.places.filter(p => p.kind === "vault" && p.wrapped && parentOf(p.wrapped) === dir && !isRoot(p.wrapped));
    }

    const placeItems = places.map(p => ({ id: p.id, name: p.name, dir: true, size: -1, modified: 0, isPlace: true, place: p }));
    const loaded = new Map();
    const failures = [];
    let pending = opened.length;
    const publish = () => {
        listing = {
            items: [...placeItems, ...[...loaded.values()].flat()],
            failures,
            loading: pending > 0,
            places: new Set(places.map(p => p.id)),
        };
        const ids = new Set(listing.items.map(item => item.id));
        selection = new Set([...selection].filter(id => ids.has(id)));
        render();
    };
    // Keep showing the old files while refreshing.
    if (listing.items.length === 0) {
        publish();
    }

    await Promise.all(opened.map(async place => {
        try {
            const items = await call("list", { id: place.id, forget });
            if (own !== generation) {
                return;
            }
            loaded.set(place.id, items.filter(visible).map(item => ({ ...item, parent: place.id, place })));
        } catch (error) {
            failures.push({ name: place.name, message: error.message });
        }
        if (own === generation) {
            pending--;
            publish();
            loadCreated();
        }
    }));
}

async function refresh() {
    if (searching) {
        return startSearch(searching.everywhere);
    }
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
    if (items.length) {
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

    const { sort, descending } = order();
    parts.push(
        el("span.space"),
        button("text", items.length ? "Trier" : SORTS[sort].label + " · " + SORTS[sort][descending ? "descending" : "ascending"],
            event => openSortMenu(event.currentTarget), "sort"),
        el("button.icon", { type: "button", title: "Actualiser (F5)", "aria-label": "Actualiser", onclick: refresh }, icon("refresh")));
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
        ["Afficher les fichiers cachés", "eye", () => {
            savePrefs({ hidden: !home.prefs.hidden });
            searching ? findFiles() : render();
        }, mark(home.prefs.hidden)],
    ]);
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
        cards.push(el("div.card", {}, el("p", {}, "Aucun cloud connecté. Reprenez les connexions de votre téléphone, ou connectez un cloud."),
            button("", "Importer du téléphone", importConfig), button("", "Ajouter un cloud", () => go({ page: "settings" }))));
    } else if (view.page === "all" && !home.common.active && !home.prefs.commonHintHidden) {
        cards.push(el("div.card", {}, el("p", {}, "Créez un dossier commun : MesDrives en garde une copie dans tous vos clouds, chiffrée là où il le faut."),
            button("", "Masquer", () => {
                savePrefs({ commonHintHidden: true });
                render();
            }), button("", "Créer", setupCommon)));
    }
    if (view.page === "common") {
        const [text, bad] = commonSummary();
        cards.push(el("div.card" + (bad ? ".bad" : ""), { id: "common-card" }, icon("sync"), el("p", {}, text),
            button("", "Détails", showCommon)));
    }
    return cards;
}

const showsOrigin = () => searching || view.page === "all";

function originCell(item) {
    if (item.isPlace) {
        const kinds = { common: "Dans tous vos clouds", vault: "Dossier chiffré", folder: "Ce PC", drive: "Ce PC" };
        return el("span.origin." + originClass(item.place), {}, el("b", {}, kinds[item.place.kind]));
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
    return item.dir ? "folder" : isImage(item) ? "image" : "file";
}

function rowFor(item, index) {
    const date = item.isPlace ? 0 : dateOf(item);
    return el("div.row" + (clipboard?.move && clipboard.items.includes(item.id) ? ".cut" : "") + (item.id === anchor ? ".focus" : ""), {
        role: "row",
        "data-index": index,
        "data-drop": item.dir ? item.id : undefined,
        "aria-selected": String(selection.has(item.id)),
        draggable: !item.isPlace,
    },
    icon(itemIcon(item)),
    el("span.name" + (item.hidden ? ".hidden-file" : ""), { title: item.name }, item.name),
    showsOrigin() && originCell(item),
    el("span.date", { title: date > 0 ? timeFormat.format(date) : "" }, date > 0 ? dateFormat.format(date) : ""),
    el("span.size", {}, item.dir ? "" : formatSize(item.size)));
}

function renderFiles() {
    const content = $("content");
    const scroll = content.scrollTop;
    shown = sortItems(listing.items);

    const parts = hints();
    if (shown.length) {
        parts.push(el("div.table" + (showsOrigin() ? ".with-origin" : ""), { role: "grid" },
            el("div.row.head", {}, el("span"),
                headCell("", "Nom", ["name"]),
                showsOrigin() && el("span"),
                headCell("", order().sort === "created" ? "Création" : "Modification", order().sort === "created" ? ["created"] : ["modified"]),
                headCell(".size", "Taille", ["size"])),
            shown.map(rowFor)));
    }
    if (listing.loading) {
        parts.push(el("div.empty", {}, el("div.waiting", {}, el("span.spinner"), searching ? "Recherche en cours…" : "Chargement…")));
    } else if (!shown.length && !(view.page === "common" && !currentDir())) {
        parts.push(el("div.empty", {}, !searching ? listing.failures.length ? "" : "Ce dossier est vide."
            : searching.query ? "Aucun fichier trouvé." : "Tapez une partie du nom. Les accents et les majuscules ne comptent pas."));
    }
    if (searching?.omitted > 0) {
        parts.push(el("p.empty", {}, plural(searching.omitted, "%d autre résultat n'est pas affiché. Précisez votre recherche.",
            "%d autres résultats ne sont pas affichés. Précisez votre recherche.")));
    }
    content.classList.toggle("droppable", !!currentDir());
    content.replaceChildren(...parts);
    content.scrollTop = scroll;
}

function updateSelection() {
    for (const row of $("content").querySelectorAll(".row[data-index]")) {
        const item = shown[row.dataset.index];
        row.setAttribute("aria-selected", String(selection.has(item.id)));
        row.classList.toggle("focus", item.id === anchor);
    }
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
    if (item.dir) {
        return go({ page: "dir", id: item.id });
    }
    const waiting = isLocal(item.id) ? null : toast("Ouverture de « " + item.name + " »…", 0);
    try {
        let result = await call("open", { id: item.id, ...options });
        if (result?.program) {
            waiting?.remove();
            if (await confirmDialog("Lancer ce programme ?", ["« " + item.name + " » n'est pas un simple document : il peut modifier votre PC. Ne l'ouvrez que si vous savez d'où il vient."], "Lancer")) {
                await openItem(item, { ...options, confirmed: true });
            }
        } else if (result?.readOnly) {
            toast("Document Google ouvert en copie : les changements ne seront pas renvoyés dans le cloud.", 8000);
        }
    } catch (error) {
        toast(error.message, 8000);
    } finally {
        waiting?.remove();
    }
}

async function preview(item) {
    const dialog = new Dialog(".viewer");
    const header = el("header", {}, el("h1", {}, item.name),
        button("text", "Ouvrir avec Windows", () => {
            dialog.close();
            openItem(item);
        }, "open"),
        el("button.icon", { type: "button", title: "Fermer", "aria-label": "Fermer", onclick: () => dialog.close() }, icon("close")));
    const show = content => dialog.element.replaceChildren(header, content);
    show(el("div.empty", {}, "Chargement…"));

    if (isImage(item)) {
        const image = el("img", { alt: item.name });
        image.onload = () => show(image);
        image.onerror = () => show(el("div.empty", {}, "Cette image ne peut pas être affichée ici."));
        image.src = "/image?id=" + encodeURIComponent(item.id);
    } else {
        try {
            show(el("pre", {}, (await call("text", { id: item.id })).text));
        } catch (error) {
            show(el("div.empty", {}, error.message));
        }
    }
}

function nameDialog(title, value, action, isDir) {
    const dialog = new Dialog();
    const name = field("Nom", { value });
    dialog.show(title, name.element, [
        button("text", "Annuler", () => dialog.close()),
        button("main", action === "create" ? "Créer" : "Renommer", () => dialog.run(async () => {
            const text = name.input.value.trim();
            if (text !== value) {
                await (action === "create" ? call("mkdir", { id: currentDir(), name: text }) : action(text));
            }
            dialog.close(text);
        })),
    ]);
    // Keep the extension when typing a new name.
    const dot = isDir ? -1 : value.lastIndexOf(".");
    name.input.setSelectionRange(0, dot > 0 ? dot : value.length);
    return dialog.done;
}

async function createFolder() {
    if (currentDir() && await nameDialog("Nouveau dossier", "", "create", true)) {
        load();
    }
}

async function renameSelection() {
    const [item] = selectedItems();
    if (!item) {
        return;
    }
    const name = await nameDialog("Renommer", item.name, name => call("rename", { id: item.id, name }), item.dir);
    if (name && name !== item.name) {
        await changed();
    }
}

// Search results are only loaded once, so they have to be loaded again.
async function changed() {
    selection.clear();
    if (searching) {
        await startSearch(searching.everywhere);
    } else {
        await load();
    }
}

async function deleteSelection() {
    const items = selectedItems();
    if (!items.length) {
        return;
    }
    const lines = [items.length === 1 ? "« " + items[0].name + " »" : null];
    if (items.some(item => isLocal(item.id))) {
        lines.push("Les fichiers du PC vont dans la Corbeille de Windows. Une clé USB ou un disque réseau n'en a pas : la suppression y est définitive.");
    }
    if (items.some(item => !isLocal(item.id))) {
        lines.push("Selon le cloud, ses fichiers vont dans sa corbeille ou sont supprimés définitivement.");
    }
    if (home.common.files && items.some(item => inside(item.id, home.common.files))) {
        lines.push("Ils seront aussi supprimés des copies du dossier commun. Ils y restent 30 jours dans « Corbeille ».");
    }
    const title = plural(items.length, "Supprimer %d élément ?", "Supprimer %d éléments ?");
    if (!await confirmDialog(title, lines.filter(Boolean), "Supprimer")) {
        return;
    }

    const waiting = toast("Suppression…", 0);
    await attempt(async () => showFailures("Certains fichiers n'ont pas été supprimés",
        await call("delete", { ids: items.map(item => item.id) })));
    waiting.remove();
    await changed();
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
    const target = currentDir();
    const files = await attempt(() => call("pick"));
    if (files?.length && target) {
        transfer(files, target, false);
    }
}

function downloadSelection() {
    const downloads = home.places.find(p => p.type === "downloads") ?? home.places.find(p => p.kind === "folder");
    if (!downloads) {
        return toast("Le dossier Téléchargements est introuvable.");
    }
    const sources = selectedItems().map(item => item.id);
    clearSelection();
    transfer(sources, downloads.id, false);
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

function transferred({ move, result, changed, queued }) {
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

    const dir = currentDir();
    if (searching ? move : view.page === "all" ? changed.some(id => isRoot(id)) : changed.includes(dir)) {
        searching ? startSearch(searching.everywhere) : load();
    }
}

// Searching.

let searchTimer = 0;

async function startSearch(everywhere) {
    const all = view.page === "all" || view.page === "settings";
    const query = $("query").value;
    searching = { query, everywhere: everywhere || all, canChoose: !all, omitted: 0 };
    selection.clear();
    generation++;
    created = { dates: new Map(), dirs: new Set() };
    listing = { items: [], failures: [], loading: !!query.trim(), places: new Set() };
    const places = !searching.everywhere && searchDir() ? [searchDir()]
        // Whole drives would take too long. They can still be searched when they are open.
        : [home.common.files, ...home.places.filter(p => p.kind !== "drive").map(p => p.id)].filter(Boolean);
    searching.places = places;
    const own = searching;
    render();
    await attempt(() => call("search.start", { places }));
    if (own === searching) {
        findFiles();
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
}

async function findFiles() {
    const own = searching;
    clearTimeout(searchTimer);
    if (!own) {
        return;
    }
    if (!own.query.trim()) {
        listing = { items: [], failures: [], loading: false, places: new Set() };
        return render();
    }
    const query = own.query;
    const result = await attempt(() => call("search.find", { query, hidden: !!home.prefs.hidden }));
    if (!result || own !== searching || query !== own.query) {
        return;
    }
    const places = new Map([commonPlace(), ...home.places].filter(Boolean).map(p => [p.id, p]));
    listing = {
        items: result.items.map(item => ({ ...item, place: places.get(item.place) ?? { id: item.place } })),
        failures: result.failures.map(f => ({ ...f, name: places.get(f.name)?.name ?? "" })),
        loading: result.loading,
        places: new Set(),
    };
    own.omitted = result.total - result.items.length;
    render();
    if (result.loading) {
        searchTimer = setTimeout(findFiles, 700);
    } else {
        loadCreated();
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
