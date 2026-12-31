// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Searching in the text of documents, see contents.go. Only the folders that the
// user has chosen are read.

let contentStatus = null;
let contentDialog = null;

// Such as "Google Drive / Papiers".
function pathText(id) {
    const place = placeOf(id);
    const path = place ? id.slice(place.id.length).replace(/^\//, "") : id;
    return [place?.name, path.replaceAll("/", " / ")].filter(Boolean).join(" / ");
}

function contentSummary() {
    if (!home.contents.length) {
        return "Trouve les documents qui contiennent un mot, même s'il n'est pas dans leur nom.";
    }
    const folders = plural(home.contents.length, "%d dossier", "%d dossiers");
    return !contentStatus ? folders + "."
        : folders + " · " + plural(contentStatus.documents, "%d document", "%d documents") + (contentStatus.reading ? " · lecture en cours…" : "");
}

function contentProgress() {
    const status = contentStatus;
    if (!status?.folders.length) {
        return [];
    }
    const lines = [];
    if (status.reading) {
        lines.push(el("div.waiting", {}, el("span.spinner"), status.todo
            ? "Lecture : " + status.done.toLocaleString("fr") + " sur " + status.todo.toLocaleString("fr") + "…" : "Recherche des documents…"));
        status.todo > 20 && lines.push(el("p.soft", {}, "Gardez MesDrives ouvert : la première lecture peut être longue. Si vous le fermez, elle reprendra à la prochaine ouverture."));
    }
    if (status.waiting) {
        lines.push(el("p", {}, "Les fichiers des clouds seront lus dès que le téléphone sera en Wi-Fi."));
    }
    lines.push(el("p", {}, plural(status.documents, "%d document peut être trouvé par son contenu.", "%d documents peuvent être trouvés par leur contenu.")));
    if (status.empty) {
        lines.push(el("p.soft", {}, plural(status.empty, "%d document n'a pas de texte, par exemple un scan.", "%d documents n'ont pas de texte, par exemple des scans.")));
    }
    if (status.failed) {
        lines.push(el("p.soft", {}, plural(status.failed, "%d document n'a pas pu être lu : abîmé, protégé ou trop grand.", "%d documents n'ont pas pu être lus : abîmés, protégés ou trop grands.")));
    }
    for (const failure of status.failures) {
        lines.push(el("p.error", {}, pathText(failure.name) + " : " + failure.message));
    }
    return lines;
}

function contentsChanged(status) {
    const isDifferent = contentStatus?.documents !== status.documents || contentStatus?.reading !== status.reading;
    contentStatus = status;
    home.contents = status.folders;
    contentDialog?.();
    if (view.page === "settings" && !searching) {
        const summary = document.getElementById("contents-summary");
        summary && (summary.textContent = contentSummary());
    }
    if (searching && isDifferent) {
        findContents();
    }
}

function showContents() {
    const dialog = new Dialog();
    const progress = el("div.body.progress", { role: "status" });
    const change = (id, add) => dialog.run(async () => {
        contentsChanged(await call("contents.set", { id, add }));
        show();
    });
    const update = () => progress.replaceChildren(...contentProgress());
    const show = () => {
        dialog.show("Chercher dans le contenu", [
            el("p", {}, "Choisissez les dossiers où vos documents doivent être lus : PDF, Word, Excel, PowerPoint, LibreOffice et texte. Leurs sous-dossiers sont compris."),
            home.contents.map(id => el("div.secret", {}, icon("folder"), el("span.grow", {}, pathText(id)),
                button("text", "Retirer", () => change(id, false)))),
            button("tonal", "Ajouter un dossier", async () => {
                const id = await chooseFolder("Quel dossier lire ?", "Lire ce dossier");
                id && change(id, true);
            }, "add"),
            progress,
            el("p.soft", {}, (onPhone() ? "Chaque fichier d'un cloud est téléchargé une fois, seulement en Wi-Fi. " : "Chaque fichier d'un cloud est téléchargé une fois. ")
                + "Son texte est gardé chiffré sur " + thisDevice() + " et n'est envoyé nulle part. Retirer un dossier efface ces textes, pas vos fichiers."),
        ].flat(), [button("main", "Fermer", () => dialog.close())]);
        update();
    };
    contentDialog = update;
    dialog.onclose = () => {
        contentDialog = null;
        render();
        view.page === "settings" && !searching && renderSettings();
    };
    show();
    attempt(async () => contentsChanged(await call("contents")));
}

let folderDialog = null;

// Resolves with the ID of the folder, or with nothing. places decides which ones
// can be chosen, and start is the folder that is shown first.
function chooseFolder(title, action, { places: isAllowed = () => true, start = currentDir(), canCreate = false } = {}) {
    const dialog = folderDialog = new Dialog();
    dialog.onclose = () => folderDialog = null;
    const places = [commonPlace(), ...home.places].filter(place => place && isAllowed(place));
    if (start && !places.some(place => place.id === placeOf(start)?.id)) {
        start = null;
    }
    let current = 0;
    const rows = (items, onclick) => el("div.choices.folders", {}, items.map(item => el("button.choice", { type: "button", onclick: () => onclick(item) },
        icon(item.kind ? placeIcon(item) : "folder"), el("span.grow", {}, item.name), icon("chevron"))));

    const show = async id => {
        const own = ++current;
        const place = id && places.find(p => p.id === id);
        const up = () => id ? show(place ? null : parentOf(id)) : dialog.close();
        const list = el("div", {});
        dialog.oncancel = up;
        dialog.show(title, [
            id && el("p", {}, el("b", {}, pathText(id))),
            list,
            id && canCreate && button("text", "Nouveau dossier", async () => {
                const name = await nameDialog("Nouveau dossier", "", "create", true, id);
                name && show(childOf(id, name));
            }, "add"),
        ].filter(Boolean), [
            button("text", id ? "Retour" : "Annuler", up),
            id && button("main", action, () => dialog.close(id)),
        ].filter(Boolean));
        if (!id) {
            list.append(rows(places, p => show(p.id)));
            return;
        }
        list.append(el("div.waiting", {}, el("span.spinner"), "Chargement…"));
        let content;
        try {
            const items = (await call("list", { id })).filter(item => item.dir && visible(item) && (home.prefs.hidden || !item.hidden));
            items.sort((a, b) => collator.compare(a.name, b.name));
            content = items.length ? rows(items, item => show(item.id)) : el("p.soft", {}, "Aucun sous-dossier.");
        } catch (error) {
            content = el("p.error", {}, error.message);
        }
        own === current && list.replaceChildren(content);
    };
    show(start);
    return dialog.done;
}

// Searching.

async function findContents() {
    const own = searching;
    const query = own?.query;
    if (!own || !home.contents.length || query.trim().length < 2) {
        if (own) {
            own.contents = null;
        }
        return;
    }
    let result;
    try {
        result = await call("contents.find", { query, places: own.places, hidden: !!home.prefs.hidden });
    } catch {
        // There is already a newer search.
        return;
    }
    if (own === searching && query === own.query) {
        own.contents = withPlaces({ ...result, failures: [] }).items;
        own.contentsTotal = result.total;
        showFound();
    }
}

// What was found by its name comes first.
function withContents(items) {
    const found = new Map((searching.contents ?? []).map(item => [item.id, item]));
    const named = items.map(item => {
        const { snippet } = found.get(item.id) ?? {};
        found.delete(item.id);
        return snippet ? { ...item, snippet } : item;
    });
    return [...named, ...[...found.values()].map(item => ({ ...item, isContent: true }))];
}

const snippetText = ({ page, before, match, after }) => el("span.snippet", {}, page > 0 && el("b", {}, "Page " + page + " · "), before, el("mark", {}, match), after);

function contentHint() {
    if (!searching?.query.trim() || listing.loading) {
        return null;
    }
    if (home.contents.length) {
        const status = contentStatus;
        return status?.reading && status.todo > 0 && el("p.empty.small", {}, "Lecture des documents en cours ("
            + status.done.toLocaleString("fr") + " sur " + status.todo.toLocaleString("fr") + ") : d'autres résultats peuvent arriver.");
    }
    return !home.prefs.contentsHintHidden && el("div.card", {}, el("p", {}, "MesDrives a cherché dans les noms des fichiers. Voulez-vous aussi chercher dans le texte de vos documents ?"),
        button("", "Masquer", () => {
            savePrefs({ contentsHintHidden: true });
            render();
        }), button("", "Choisir", showContents));
}
