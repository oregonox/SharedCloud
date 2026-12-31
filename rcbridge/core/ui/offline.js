// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Files of clouds that can be read without a connection, see offline.go.

let offlineStatus = null;
let offlineDialog = null;

const isMarked = item => home.offline.some(mark => mark.id === item.id);
// This includes everything in a folder that is kept.
const isKept = item => home.offline.some(mark => mark.id === item.id || mark.dir && inside(item.id, mark.id));

const offlineBadge = item => isKept(item) && el("span.kept", { title: "Gardé hors connexion" }, icon("offline"));

function offlineEntry(items) {
    if (!items.length || items.some(item => isLocal(item.id) || isRoot(item.id))) {
        return null;
    }
    const missing = items.filter(item => !isKept(item));
    if (missing.length) {
        return ["Garder hors connexion", "offline", () => setOffline(missing, true)];
    }
    const marked = items.filter(isMarked);
    return marked.length === items.length && ["Ne plus garder hors connexion", "offline", () => setOffline(marked, false)];
}

function offlineDirEntry() {
    const dir = currentDir();
    const [label, ...rest] = dir && offlineEntry([{ id: dir, dir: true }]) || [];
    return label && [label === "Garder hors connexion" ? "Garder ce dossier hors connexion" : "Ne plus garder ce dossier hors connexion", ...rest];
}

async function setOffline(items, add) {
    const marks = items.map(({ id, dir }) => ({ id, dir }));
    await attempt(async () => {
        useOffline(await call("offline.set", { items: marks, add }));
        toast(!add ? "Copie retirée de " + thisDevice() + ". Le cloud n'a pas changé."
            : offlineStatus.waiting === "wifi" ? "Téléchargement dès que le téléphone sera en Wi-Fi."
            : "Téléchargement en cours. La copie suivra ensuite les changements du cloud.");
    });
    selection.clear();
    view.page === "offline" && !searching ? load() : render();
}

function useOffline(status) {
    offlineStatus = status;
    home.offline = status.items.map(({ id, dir }) => ({ id, dir }));
}

function offlineSummary() {
    if (!home.offline.length) {
        return "Gardez des fichiers de vos clouds sur " + thisDevice() + " pour les lire sans Internet.";
    }
    const count = plural(home.offline.length, "%d élément", "%d éléments");
    if (!offlineStatus) {
        return count + ".";
    }
    const { running, done, todo, waiting, failures, items } = offlineStatus;
    const size = formatSize(items.reduce((sum, item) => sum + item.stored, 0));
    return count + " · " + size + (running ? " · téléchargement " + (todo ? done.toLocaleString("fr") + " sur " + todo.toLocaleString("fr") : "") + "…"
        : waiting === "wifi" ? " · en attente du Wi-Fi" : waiting === "paused" ? " · en pause"
        : failures.length ? " · incomplet" : items.every(item => item.ready) ? " · à jour" : "");
}

function offlineChanged(status) {
    useOffline(status);
    offlineDialog?.();
    if (searching) {
        return;
    }
    if (view.page === "settings") {
        const summary = document.getElementById("offline-summary");
        summary && (summary.textContent = offlineSummary());
    } else if (view.page === "offline") {
        publishOffline();
    }
}

function publishOffline(loading = false) {
    const items = offlineStatus?.items ?? home.offline.map(mark => ({ ...mark, name: nameOf(mark.id), size: -1, modified: 0, parent: parentOf(mark.id) }));
    listing = {
        items: items.map(item => ({ ...item, place: placeOf(item.id) ?? { id: item.id } })),
        failures: (offlineStatus?.failures ?? []).map(({ name, message }) => ({ name: name && nameOf(name), message })),
        loading,
        places: new Set(),
    };
    const ids = new Set(items.map(item => item.id));
    selection = new Set([...selection].filter(id => ids.has(id)));
    render();
}

async function loadOffline(own, forget) {
    publishOffline(!offlineStatus);
    await attempt(async () => {
        if (forget) {
            await call("offline.run");
        }
        useOffline(await call("offline"));
    });
    own === generation && publishOffline();
}

const offlineHint = () => view.page === "offline" && home.offline.length > 0
    && el("div.card", { id: "offline-card" }, icon("offline"), el("p", {}, offlineSummary()), button("", "Réglages", showOffline));

// What is on the device, for folders of clouds that can't be reached.
async function keptItems(dir) {
    if (isLocal(dir) || !home.offline.length) {
        return [];
    }
    return call("offline.list", { id: dir }).catch(() => []);
}

function showOffline() {
    const dialog = new Dialog();
    const run = block => dialog.run(async () => {
        useOffline(await block());
        show();
    });
    const summary = el("p", { role: "status" });
    const show = () => {
        dialog.show("Fichiers hors connexion", [
            summary,
            (offlineStatus?.items ?? []).map(item => el("div.secret", {}, icon(item.dir ? "folder" : "file"),
                el("span.grow", {}, pathText(item.id), el("p.soft.small", {}, item.ready ? formatSize(item.stored) : "Pas encore téléchargé")),
                button("text", "Retirer", () => run(() => call("offline.set", { items: [{ id: item.id, dir: item.dir }], add: false }))))),
            !home.offline.length && el("p.soft", {}, "Pour en ajouter : " + (compact.matches ? "appuyez longuement sur un fichier ou un dossier, puis sur les trois points"
                : "faites un clic droit sur un fichier ou un dossier") + " : « Garder hors connexion »."),
            onPhone() && el("label.check", {}, el("input", { type: "checkbox", checked: !!offlineStatus?.mobile, onchange: event => run(() => call("offline.mobile", { enabled: event.target.checked })) }),
                el("span", {}, "Télécharger aussi avec les données mobiles", el("p.soft.small", {}, "Sinon, MesDrives attend le Wi-Fi."))),
            home.offline.length > 0 && button("tonal", "Mettre à jour maintenant", () => attempt(() => call("offline.run")), "sync"),
            el("p.soft", {}, "Les copies sont chiffrées sur " + thisDevice() + ". Sans Internet, on peut les lire mais pas les modifier. Les retirer d'ici ne supprime rien dans le cloud."),
        ].flat().filter(Boolean), [button("main", "Fermer", () => dialog.close())]);
        update();
    };
    const update = () => summary.textContent = home.offline.length ? offlineSummary() : "Aucun fichier n'est gardé pour le moment.";
    offlineDialog = update;
    dialog.onclose = () => {
        offlineDialog = null;
        view.page === "settings" && !searching ? renderSettings() : view.page === "offline" ? load() : render();
    };
    show();
    run(() => call("offline"));
}
