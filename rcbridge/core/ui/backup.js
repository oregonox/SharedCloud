// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// The automatic copies of new photos, see backup.go, and what other apps send to
// this one.

let backupDialog = null;

// Returns a text and whether the user should look at it.
function backupSummary() {
    const status = home.backup;
    if (!status?.enabled) {
        return ["Copie les nouvelles photos de " + thisDevice() + " dans le cloud ou le dossier chiffré de votre choix.", false];
    }
    if (status.running) {
        return ["Copie en cours : " + status.done.toLocaleString("fr") + " sur " + status.todo.toLocaleString("fr") + "…", false];
    }
    if (status.failures.length) {
        return [status.failures[0].message, true];
    }
    const missing = plural(status.todo, "%d photo attend", "%d photos attendent");
    if (status.waiting === "wifi") {
        return [missing + " le Wi-Fi.", false];
    } else if (status.waiting === "paused") {
        return ["En pause. " + missing + " d'être copiée" + (status.todo < 2 ? "" : "s") + ".", false];
    }
    return [status.lastSuccess ? "À jour. Dernière vérification : " + timeFormat.format(status.lastSuccess) + "." : "Activée.", false];
}

function backupChanged(status) {
    const old = home.backup;
    home.backup = status;
    backupDialog?.();
    if (view.page === "settings" && !searching) {
        const summary = document.getElementById("backup-summary");
        summary && (summary.textContent = backupSummary()[0]);
        updateSettingsStatus();
        return;
    }
    const isDone = old?.running && !status.running;
    if (isDone && photos) {
        photos.time = 0;
    }
    if (searching) {
        return;
    }
    const dir = currentDir();
    if (isDone && (onPhotos() || dir && status.target && (dir === status.target || inside(dir, status.target)))) {
        load();
    } else if (JSON.stringify(old?.failures) !== JSON.stringify(status.failures)) {
        render();
    }
}

function backupHint() {
    const status = home.backup;
    return status?.enabled && status.failures.length > 0 && ["all", "photos", "common"].includes(view.page)
        && el("div.card.bad", {}, el("p", {}, "Sauvegarde des photos : " + status.failures[0].message), button("", "Détails", showBackup));
}

// The folder of the camera, if this app may see it.
function defaultSources() {
    const phone = home.places.find(p => p.kind === "phone");
    const folder = phone ? childOf(phone.id, "DCIM") : home.places.find(p => p.type === "pictures")?.id
        ?? home.places.find(p => p.kind === "folder" && /^(DCIM|Camera)$/i.test(p.name))?.id;
    return folder ? [folder] : [];
}

function sourceText(id) {
    return pathText(id) + (nameOf(id) === "DCIM" ? " (appareil photo)" : "");
}

function backupProgress(isSaved) {
    const status = home.backup;
    if (!status?.enabled || !isSaved) {
        return [];
    }
    const [text] = backupSummary();
    return [
        status.running ? el("div.waiting", {}, el("span.spinner"), text) : !status.failures.length && el("p", {}, text),
        status.failures.map(failure => el("p.error", {}, (failure.name ? failure.name + " : " : "") + failure.message)),
        status.running ? button("text", "Arrêter", () => attempt(() => call("backup.stop")), "close")
            : button("tonal", "Sauvegarder maintenant", () => attempt(() => call("backup.run")), "sync"),
    ].flat().filter(Boolean);
}

function showBackup() {
    const dialog = new Dialog();
    const progress = el("div.body.progress", { role: "status" });
    const isOn = () => !!home.backup?.enabled;
    const saved = () => {
        const { enabled, sources, target, videos, mobile, since } = home.backup;
        return { sources: sources.length ? sources : defaultSources(), target, videos: enabled ? videos : true, mobile, onlyNew: since > 0 };
    };
    let draft = saved();
    const isSaved = () => isOn() && JSON.stringify(draft) === JSON.stringify(saved());

    const set = enabled => dialog.run(async () => {
        home.backup = await call("backup.set", { ...draft, enabled });
        if (!enabled) {
            dialog.close();
            toast("Sauvegarde désactivée. Les photos déjà copiées restent dans le cloud.");
            return;
        }
        draft = saved();
        show();
        // This is where the progress is.
        dialog.element.scrollTop = 0;
    });
    const change = values => {
        draft = { ...draft, ...values };
        show();
    };
    const check = (label, key, helper) => el("label.check", {},
        el("input", { type: "checkbox", checked: draft[key], onchange: event => change({ [key]: event.target.checked }) }),
        el("span", {}, label, helper && el("p.soft.small", {}, helper)));
    const range = (label, onlyNew) => el("label.check.choice", {},
        el("input", { type: "radio", name: "range", checked: draft.onlyNew === onlyNew, onchange: () => change({ onlyNew }) }), el("span", {}, label));

    const show = () => {
        const scroll = dialog.element.scrollTop;
        dialog.show("Sauvegarde des photos", [
            progress,
            el("p", {}, "Les nouvelles photos sont copiées automatiquement. Rien n'est jamais supprimé, ni sur " + thisDevice() + " ni dans le cloud."),
            el("h2", {}, "Photos à copier"),
            draft.sources.map(id => el("div.secret", {}, icon("folder"), el("span.grow", {}, sourceText(id)),
                button("text", "Retirer", () => change({ sources: draft.sources.filter(other => other !== id) })))),
            button(draft.sources.length ? "text" : "tonal", "Ajouter un dossier", async () => {
                if (!home.places.some(isDevicePlace)) {
                    // Nothing can be chosen without any access.
                    await accessDialog();
                    draft.sources.length || change({ sources: defaultSources() });
                    return;
                }
                const id = await chooseFolder("Quelles photos copier ?", "Copier ce dossier", { places: isDevicePlace, start: null });
                id && change({ sources: [...draft.sources.filter(other => other !== id && !inside(other, id)), id] });
            }, "add"),
            el("h2", {}, "Où les copier"),
            draft.target && el("div.secret", {}, icon(placeOf(draft.target) ? placeIcon(placeOf(draft.target)) : "cloud"), el("span.grow", {}, pathText(draft.target))),
            button(draft.target ? "text" : "tonal", draft.target ? "Changer" : "Choisir un dossier", async () => {
                const id = await chooseFolder("Où copier vos photos ?", "Copier ici", { places: place => !isLocal(place.id), start: draft.target || null, canCreate: true });
                id && change({ target: id });
            }, "folder"),
            el("p.soft", {}, "MesDrives y crée un dossier par mois. Dans un dossier chiffré, vos photos sont chiffrées avant l'envoi."),
            el("h2", {}, "Réglages"),
            range("Toutes les photos", false),
            range("Seulement les nouvelles, à partir de maintenant", true),
            check("Copier aussi les vidéos", "videos"),
            onPhone() && check("Copier aussi avec les données mobiles", "mobile", "Sinon, MesDrives attend le Wi-Fi."),
            !onPhone() && el("p.soft", {}, "Sur ce PC, la copie se fait quand MesDrives est ouvert."),
        ].flat().filter(Boolean), [
            isOn() && button("text", "Désactiver", () => set(false)),
            button("text", isSaved() ? "Fermer" : "Annuler", () => dialog.close()),
            !isSaved() && button("main", isOn() ? "Enregistrer" : "Activer", () => set(true)),
        ].filter(Boolean));
        dialog.element.scrollTop = scroll;
        update();
    };
    const update = () => progress.replaceChildren(...backupProgress(isSaved()));
    backupDialog = update;
    dialog.onclose = () => {
        backupDialog = null;
        view.page === "settings" && !searching ? renderSettings() : render();
    };
    show();
}

// Files or a text from another app. The user only chooses the folder.
async function appReceive({ files, failed, text, name }) {
    await attempt(refreshHome);
    // The user may have forgotten an older one.
    folderDialog?.close();
    if (failed) {
        toast(plural(failed, "L'autre appli n'a pas donné accès à %d fichier.", "L'autre appli n'a pas donné accès à %d fichiers."), 8000);
    }
    if (text) {
        const id = await attempt(() => call("received.text", { name, text }));
        files = id ? [id] : [];
    }
    if (!files.length) {
        return;
    }
    if (!commonPlaces().length && !home.places.length) {
        toast("Connectez d'abord un cloud, puis recommencez le partage.", 8000);
        return go({ page: "settings" });
    }

    const title = text ? "Où enregistrer ce texte ?" : files.length === 1 ? "Où enregistrer « " + nameOf(files[0]) + " » ?"
        : "Où enregistrer ces " + files.length.toLocaleString("fr") + " fichiers ?";
    const target = await chooseFolder(title, "Enregistrer ici", { start: home.prefs.shareFolder ?? null, canCreate: true });
    if (!target || !await transfer(files, target, false)) {
        return;
    }
    savePrefs({ shareFolder: target });
    go({ page: "dir", id: target });
}
