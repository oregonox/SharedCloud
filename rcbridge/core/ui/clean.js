// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Getting more free space: large files, duplicates, photos that are already in a
// cloud, and the trash of the phone.

"use strict";

const PAGE_TITLES = { large: "Gros fichiers", doubles: "Doublons", trash: "Corbeille" };

const isCleaning = () => view.page === "large" || view.page === "doubles";
const isTrash = () => view.page === "trash" && !searching;

// Large files and duplicates. Looking for them takes a while, so the result is
// kept: { step, done, todo, large, groups, failures, time }.
let cleaning = null;
let cleaningTimer = 0;

async function loadClean(own, forget) {
    if (cleaning && !forget && (cleaning.step || Date.now() - cleaning.time < PHOTOS_VALID)) {
        showClean();
        return cleaning.step && updateClean();
    }
    cleaning = { step: "search", done: 0, todo: 0, large: [], groups: [], failures: [], time: 0 };
    showClean();
    try {
        await call("clean.start", { places: searchPlaces() });
        own === generation && updateClean();
    } catch (error) {
        cleaning = { ...cleaning, step: "", failures: [{ message: error.message }] };
        own === generation && showClean();
    }
}

async function updateClean() {
    const own = cleaning;
    clearTimeout(cleaningTimer);
    const status = await call("clean").catch(() => null);
    if (!status || own !== cleaning || !own.step || !isCleaning()) {
        return;
    }
    const isNew = status.step !== own.step;
    const { failures } = withPlaces({ items: [], failures: status.failures });
    Object.assign(own, { ...status, failures, large: withPlaces({ items: status.large, failures: [] }).items,
        groups: status.groups.map(group => ({ ...group, items: withPlaces({ items: group.items, failures: [] }).items })),
        time: Date.now() });
    if (!searching && isNew) {
        showClean();
    } else {
        $("content").querySelector(".clean-step")?.replaceChildren(cleanStep());
    }
    if (own.step) {
        cleaningTimer = setTimeout(updateClean, 700);
    } else {
        call("clean.stop").catch(() => {});
    }
}

// Searching everywhere uses the connection, so don't do it for nothing.
function leaveCleaning(target) {
    if (isCleaning() && cleaning?.step && target.page !== "large" && target.page !== "doubles") {
        cleaning = null;
        call("clean.stop").catch(() => {});
    }
}

function showClean() {
    const isLarge = view.page === "large";
    const { step, large, groups, failures } = cleaning;
    listing = {
        items: isLarge ? large : groups.flatMap((group, index) => group.items.map(item => ({ ...item, group: index }))),
        failures, loading: isLarge ? step === "search" : !!step, places: new Set(),
    };
    const ids = new Set(listing.items.map(item => item.id));
    selection = new Set([...selection].filter(id => ids.has(id)));
    render();
    if (restoreScroll && !listing.loading) {
        $("content").scrollTop = restoreScroll;
        restoreScroll = 0;
    }
}

function forgetCleaned(isThere) {
    if (cleaning && !cleaning.step) {
        cleaning.large = cleaning.large.filter(isThere);
        cleaning.groups = cleaning.groups.map(group => ({ ...group, items: group.items.filter(isThere) })).filter(group => group.items.length > 1);
    }
}

const cleanStep = () => cleaning?.step === "compare"
    ? "Comparaison des fichiers : " + cleaning.done.toLocaleString("fr") + " sur " + cleaning.todo.toLocaleString("fr") + "…"
    : "Recherche dans tous vos fichiers… Cela peut prendre quelques minutes.";
const cleanProgress = () => el("span.clean-step", {}, cleanStep());
const nothingToClean = () => view.page === "large" ? "Aucun fichier de plus de 10 Mo." : "Aucun doublon trouvé.";

const wasted = groups => groups.reduce((sum, { items }) => sum + items[0].size * (items.length - 1), 0);

function cleanHint() {
    if (!isCleaning() || listing.loading || !shown.length && !listing.items.length) {
        return null;
    }
    const text = view.page === "large" ? "Les fichiers de plus de 10 Mo, du plus gros au plus petit."
        : plural(cleaning.groups.reduce((sum, { items }) => sum + items.length - 1, 0), "%d copie en trop", "%d copies en trop") + " : "
            + formatSize(wasted(cleaning.groups)) + " à gagner. Un fichier rangé dans deux endroits différents, par exemple le téléphone et un cloud, n'est pas un doublon.";
    return el("div.card", { id: "clean-card" }, icon("broom"), el("p", {}, text),
        view.page === "doubles" && button("", "Choisir les copies en trop", selectDoubles));
}

function doubleHeading(index) {
    if (searching || view.page !== "doubles" || !shown[index] || shown[index - 1]?.group === shown[index].group) {
        return null;
    }
    const { items, sure } = cleaning.groups[shown[index].group];
    return el("h2.month.double", {}, el("span", {}, items.length.toLocaleString("fr") + " fois le même fichier"),
        el("span.soft", {}, formatSize(wasted([{ items }])) + " en trop" + (sure ? "" : " · à vérifier : même nom, même taille et même date")));
}

// The one that is kept comes first. Groups that were not really compared are left
// to the user.
function selectDoubles() {
    selection = new Set(cleaning.groups.filter(group => group.sure).flatMap(group => group.items.slice(1).map(item => item.id)));
    anchor = null;
    updateSelection();
    if (!selection.size) {
        toast("Ces fichiers n'ont pas pu être comparés. Choisissez-les vous-même.");
    }
}

function doubleWarning(items) {
    if (view.page !== "doubles") {
        return null;
    }
    const ids = new Set(items.map(item => item.id));
    const gone = cleaning.groups.filter(group => group.items.every(item => ids.has(item.id)));
    return gone.length > 0 && "Attention : " + plural(gone.length, "vous avez choisi tous les exemplaires de « " + gone[0].items[0].name + " ». Il n'en restera aucun.",
        "pour %d fichiers, vous avez choisi tous les exemplaires. Il n'en restera aucun.");
}

function cleanBar() {
    const chip = (page, label) => el("button.chip", { type: "button", "aria-pressed": String(view.page === page),
        onclick: () => view.page !== page && go({ page }, false) }, label);
    return el("div.chips", {}, chip("large", "Gros fichiers"), chip("doubles", "Doublons"),
        !compact.matches && el("span.space"),
        !compact.matches && iconButton("Actualiser (F5)", "refresh", refresh));
}

// The trash.

async function loadTrash(own) {
    const publish = (items, failures, loading) => {
        listing = { items, failures, loading, places: new Set() };
        const ids = new Set(items.map(item => item.id));
        selection = new Set([...selection].filter(id => ids.has(id)));
        render();
    };
    listing.items.length || publish([], [], true);
    try {
        const items = await call("trash");
        own === generation && publish(items.map(item => ({ ...item, parent: parentOf(item.origin),
            place: placeOf(item.origin) ?? { id: item.origin, name: "Téléphone" }, note: daysLeft(item) })), [], false);
    } catch (error) {
        own === generation && publish([], [{ message: error.message }], false);
    }
}

function daysLeft(item) {
    const days = Math.max(0, Math.ceil(30 - (Date.now() - item.deleted) / 86400000));
    return plural(days, "Encore %d jour", "Encore %d jours");
}

const trashHint = () => isTrash() && !listing.loading && listing.items.length > 0
    && el("div.card", {}, icon("delete"), el("p", {}, "Ce que vous supprimez de ce téléphone reste ici 30 jours. Les fichiers des clouds vont dans la corbeille de chaque cloud."));

const trashBar = items => el("div.chips", {},
    items.length ? [el("span.count", {}, plural(items.length, "%d sélectionné", "%d sélectionnés")),
        button("text", "Restaurer", () => restoreTrash(items), "undo"),
        button("text.warn", "Supprimer définitivement", () => emptyTrash(items), "delete")]
        : listing.items.length > 0 && button("text.warn", "Vider la corbeille", () => emptyTrash(listing.items), "delete"));

// Both return whether it worked.
async function restoreTrash(items) {
    removeUndo();
    const failures = await attempt(() => call("trash.restore", { keys: items.map(item => item.key) }));
    await changed();
    if (failures && !failures.length) {
        toast(plural(items.length, "« " + items[0].name + " » est de nouveau dans « " + pathText(parentOf(items[0].origin)) + " ».", "%d éléments restaurés."));
    }
    failures && showFailures("Certains fichiers n'ont pas été restaurés", failures);
    return !!failures && !failures.length;
}

async function emptyTrash(items) {
    const title = items.length === listing.items.length && items.length > 1 ? "Vider la corbeille ?"
        : plural(items.length, "Supprimer définitivement ?", "Supprimer %d éléments définitivement ?");
    if (!await confirmDialog(title, [items.length === 1 ? "« " + items[0].name + " »" : plural(items.length, "", "%d éléments"), "Il ne sera plus possible de revenir en arrière."], "Supprimer")) {
        return false;
    }
    removeUndo();
    const failures = await attempt(() => call("trash.delete", { keys: items.map(item => item.key) }));
    await changed();
    failures && showFailures("Certains fichiers n'ont pas été supprimés", failures);
    return !!failures && !failures.length;
}

// Photos that are already in a cloud.

const FREE_AGES = { all: ["Toutes", 0], month: ["De plus d'un mois", 30], half: ["De plus de six mois", 183], year: ["De plus d'un an", 365] };
const FREE_BATCH = 9;

// Set while the dialog is open and nothing has been deleted yet.
let freeDialog = null;

function freeSpace() {
    if (!onPhotos()) {
        go({ page: "photos" });
    }
    const dialog = new Dialog();
    const choice = { age: "month", favorites: true };
    const details = el("div.body", { role: "status" });
    const action = button("danger", "Libérer", () => freePhotos(dialog, candidates()));

    const candidates = () => {
        const limit = Date.now() - FREE_AGES[choice.age][1] * 86400000;
        const { copies } = photoCopies();
        return listing.items.filter(item => copies.has(item.id) && (choice.age === "all" || photoTime(item) < limit)
            && !(choice.favorites && isFavorite(item)));
    };
    const update = () => {
        const isReady = knowsSaved() && onPhotos();
        const items = isReady ? candidates() : [];
        action.disabled = !items.length;
        details.replaceChildren(...!isReady ? [el("div.waiting", {}, el("span.spinner"), "Recherche des photos dans vos clouds…")]
            : items.length ? [el("p.freed", {}, el("b", {}, formatSize(totalSize(items))), " à libérer : " + countPhotos(items) + ".")]
                : [el("p", {}, "Aucune photo de ce téléphone n'a de copie dans un cloud pour ce choix.")]);
    };

    dialog.show("Libérer de la place", [
        el("p", {}, "Supprime de ce téléphone les photos et les vidéos qui ont déjà une copie dans un cloud. Vous les verrez toujours dans « Photos », avec une connexion."),
        el("div.ages", {}, Object.entries(FREE_AGES).map(([age, [label]]) => el("label.check", {},
            el("input", { type: "radio", name: "age", checked: choice.age === age, onchange: () => {
                choice.age = age;
                update();
            } }), label))),
        home.favorites.length > 0 && el("label.check", {}, el("input", { type: "checkbox", checked: true, onchange: event => {
            choice.favorites = event.target.checked;
            update();
        } }), "Garder mes favoris sur le téléphone"),
        details,
        el("p.soft.small", {}, "Chaque copie est vérifiée juste avant. Une photo dont la copie manque ou est différente reste sur le téléphone. Cette suppression ne passe pas par la corbeille, sinon la place ne serait pas libérée."),
    ], [button("text", "Annuler", () => dialog.close()), action]);
    freeDialog = { update };
    dialog.done.then(() => freeDialog = null);
    update();
}

const totalSize = items => items.reduce((sum, item) => sum + item.size, 0);

async function freePhotos(dialog, items) {
    const { copies } = photoCopies();
    freeDialog = null;
    let isStopped = false;
    const bar = el("progress", { max: items.length, value: 0 });
    const text = el("p", { role: "status" });
    const stop = button("text", "Arrêter", () => {
        isStopped = true;
        stop.disabled = true;
    });
    dialog.show("Libérer de la place", [bar, text], [stop]);
    dialog.oncancel = () => stop.click();

    const freed = new Set();
    const failures = [];
    let done = 0;
    let broken = null;
    for (let i = 0; i < items.length && !isStopped && !broken; i += FREE_BATCH) {
        text.textContent = "Vérification des copies : " + done.toLocaleString("fr") + " sur " + items.length.toLocaleString("fr") + "…";
        const batch = items.slice(i, i + FREE_BATCH);
        try {
            const result = await call("photos.free", { photos: batch.map(item => ({ id: item.id, copies: copies.get(item.id).map(copy => copy.id) })) });
            result.freed.forEach(id => freed.add(id));
            failures.push(...result.failures);
            // Without a connection, all others would fail too.
            broken = !result.freed.length && result.failures.length === FREE_BATCH && failures.length > 3 * FREE_BATCH ? "Trop de copies n'ont pas pu être vérifiées." : null;
        } catch (error) {
            broken = error.message;
        }
        bar.value = done = Math.min(items.length, i + batch.length);
    }

    const gone = items.filter(item => freed.has(item.id));
    forgetItems(gone);
    await attempt(refreshHome);
    onPhotos() && showPhotos();
    dialog.oncancel = () => dialog.close();
    dialog.show(gone.length ? formatSize(totalSize(gone)) + " libérés" : "Rien n'a été supprimé", [
        gone.length > 0 && el("p", {}, countPhotos(gone) + plural(gone.length, " n'est plus sur ce téléphone.", " ne sont plus sur ce téléphone.")),
        isStopped && el("p", {}, "Arrêté avant la fin."),
        broken && el("p", {}, broken),
        failures.length > 0 && el("p", {}, plural(failures.length, "%d est restée sur le téléphone :", "%d sont restées sur le téléphone :")),
        failures.length > 0 && el("ul.plain", {}, failures.slice(0, 50).map(failure => el("li", {}, el("b", {}, failure.name), " : ", failure.message))),
    ], [button("main", "Fermer", () => dialog.close())]);
}

const cleanSettings = () => [
    onPhone() && entry("image", "Libérer de la place", "Supprime du téléphone les photos qui ont déjà une copie dans un cloud.",
        hasClouds() && button("tonal", "Choisir", freeSpace)),
    entry("broom", "Gros fichiers et doublons", "Ce qui prend le plus de place sur " + thisDevice() + " et dans vos clouds.", button("text", "Chercher", () => go({ page: "large" }))),
    onPhone() && entry("delete", "Corbeille", "Ce que vous avez supprimé de ce téléphone depuis 30 jours.", button("text", "Ouvrir", () => go({ page: "trash" }))),
];
