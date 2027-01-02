// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Copies everything from the zip files of Google Photos to a cloud, see takeout.go.

let googleDialog = null;

// Returns a text and whether the user should look at it.
function googleSummary() {
    const status = home.google;
    if (status?.active) {
        const count = status.done.toLocaleString("fr") + " sur " + status.todo.toLocaleString("fr");
        if (status.preparing) {
            return ["Lecture des fichiers de Google…", false];
        } else if (status.running) {
            return ["Importation : " + count + " · " + formatSize(status.bytes) + " sur " + formatSize(status.total), false];
        } else if (status.failures.length) {
            return [(status.failures[0].name ? status.failures[0].name + " : " : "") + status.failures[0].message, true];
        }
        const text = status.todo ? " (" + count + ")" : "";
        return [status.waiting === "wifi" ? "En attente du Wi-Fi" + text + "." : "En pause" + text + ".", false];
    }
    if (status?.finished) {
        return ["Terminé : " + plural(status.copied, "%d photo ou vidéo importée", "%d photos et vidéos importées")
            + (status.damaged ? ", " + plural(status.damaged, "%d abîmée", "%d abîmées") : "") + ".", status.damaged > 0];
    }
    return ["Copie vos photos de Google Photos dans le cloud ou le dossier chiffré de votre choix.", false];
}

function googleChanged(status) {
    const old = home.google;
    home.google = status;
    googleDialog?.(old);
    const isDone = old?.running && !status.running;
    if (isDone) {
        photos && (photos.time = 0);
        // The albums may be new.
        attempt(refreshHome);
    }
    for (const id of ["google-summary", "google-hint"]) {
        const text = document.getElementById(id);
        text && (text.textContent = googleSummary()[0]);
    }
    updateSettingsStatus();
    if (searching || view.page === "settings") {
        return;
    }
    const dir = currentDir();
    if (isDone && (onPhotos() || dir && (dir === status.target || inside(dir, status.target)))) {
        load();
    } else if (old?.active !== status.active || old?.running !== status.running) {
        render();
    }
}

function googleHint() {
    const status = home.google;
    const bad = status?.active && status.failures.length > 0;
    return status?.active && ["all", "photos", "common"].includes(view.page) && el("div.card" + (bad ? ".bad" : ""), {}, icon("download"),
        el("p", {}, "Google Photos. ", el("span", { id: "google-hint" }, googleSummary()[0])), button("", "Détails", showGoogle));
}

// Where there may not be enough space. Every cloud of a common folder needs all of
// it.
async function missingSpace(target, bytes) {
    const place = placeOf(target);
    const names = place?.kind === "common" ? commonOf(place.group).clouds.map(cloud => cloud.name) : [place?.wrapped ? vaultCloud(place) : place?.name];
    const found = await Promise.all(names.filter(Boolean).map(async name => {
        const { free } = await call("usage", { name }).catch(() => ({}));
        return typeof free === "number" && free < bytes && name + " (" + formatSize(free) + " libres)";
    }));
    return found.filter(Boolean);
}

const googleSteps = () => el("ol.steps", {},
    el("li", {}, "Ouvrez Google Takeout avec le bouton ci-dessous, et connectez-vous à votre compte Google."),
    el("li", {}, "Touchez « Tout désélectionner », puis cochez seulement « Google Photos »."),
    el("li", {}, "Tout en bas, touchez « Étape suivante ». Gardez le format « .zip »"
        + (onPhone() ? " et la taille de 2 Go." : ". Avec beaucoup de photos, choisissez 10 Go par fichier.")),
    el("li", {}, "Google vous envoie un e-mail quand c'est prêt : parfois en quelques heures, parfois en quelques jours."),
    el("li", {}, "Téléchargez tous les fichiers dans un même dossier. Ne les décompressez pas."));

function showGoogle() {
    const dialog = new Dialog();
    const progress = el("div.body.progress", { role: "status" });
    let draft = null;
    const reset = () => draft = {
        source: "", found: null, small: [], albums: true,
        target: home.backup?.target || (commonPlaces().length ? childOf(commonPlaces()[0].id, "Photos") : ""),
    };
    reset();

    const check = async () => {
        draft.found = draft.source ? await call("google.look", { source: draft.source }) : null;
        draft.small = draft.found && draft.target ? await missingSpace(draft.target, draft.found.bytes) : [];
    };
    const change = values => dialog.run(async () => {
        draft = { ...draft, ...values };
        try {
            await check();
        } catch (error) {
            draft = { ...draft, source: "", found: null };
            show();
            throw error;
        }
        show();
    });
    const chooseSource = async () => {
        if (onPhone() && !home.places.length) {
            return accessDialog();
        }
        const id = await chooseFolder("Où sont les fichiers de Google ?", "Choisir ce dossier", { start: draft.source || null });
        id && change({ source: id });
    };
    const chooseTarget = async () => {
        const id = await chooseFolder("Où copier vos photos ?", "Copier ici", { places: place => !isLocal(place.id), start: null, canCreate: true });
        id && change({ target: id });
    };
    const start = () => dialog.run(async () => {
        const { source, target, albums } = draft;
        home.google = await call("google.start", { source, target, albums });
        show();
    });
    const end = () => dialog.run(async () => {
        home.google = await call("google.end");
        reset();
        show();
    });

    const found = ({ zips, photos, bytes, albums, missing, failures }) => [
        el("p", {}, plural(photos, "%d photo ou vidéo", "%d photos et vidéos") + " (" + formatSize(bytes) + ") dans " + plural(zips, "%d fichier", "%d fichiers") + "."),
        missing.length > 0 && el("p.error", {}, "Il manque sans doute : " + missing.join(", ") + ". Téléchargez-les aussi dans ce dossier, puis choisissez-le de nouveau."),
        failures.map(({ name, message }) => el("p.error", {}, name + " : " + message)),
        albums > 0 && el("label.check", {}, el("input", { type: "checkbox", checked: draft.albums, onchange: ({ target }) => draft.albums = target.checked }),
            el("span", {}, "Recréer aussi les albums (" + albums.toLocaleString("fr") + ")")),
    ];
    const setup = () => dialog.show("Importer Google Photos", [
        el("p", {}, "Google ne laisse pas les autres applis lire toutes vos photos. Mais il peut vous en préparer une copie, que MesDrives range ensuite dans votre cloud avec les bonnes dates et sans doublons."),
        el("h2", {}, "1. Demander la copie à Google"),
        googleSteps(),
        button("tonal", "Ouvrir Google Takeout", () => attempt(() => call("google.open")), "download"),
        el("h2", {}, "2. Choisir le dossier des fichiers .zip"),
        draft.source && el("div.secret", {}, icon("folder"), el("span.grow", {}, pathText(draft.source))),
        draft.found && found(draft.found),
        button(draft.source ? "text" : "tonal", draft.source ? "Changer" : "Choisir le dossier", chooseSource, "folder"),
        !draft.source && el("p.soft", {}, "Ils peuvent être sur " + thisDevice() + " ou dans un de vos clouds, par exemple si Google les a mis dans Google Drive."),
        el("h2", {}, "3. Choisir où copier les photos"),
        draft.target && el("div.secret", {}, icon(placeOf(draft.target) ? placeIcon(placeOf(draft.target)) : "cloud"), el("span.grow", {}, pathText(draft.target))),
        draft.small.length > 0 && el("p.error", {}, "Pas assez de place dans : " + draft.small.join(", ") + "."),
        button(draft.target ? "text" : "tonal", draft.target ? "Changer" : "Choisir un dossier", chooseTarget, "folder"),
        el("p.soft", {}, "MesDrives y crée un dossier par mois. Dans un dossier chiffré, vos photos sont chiffrées avant l'envoi."),
    ].flat(2).filter(Boolean), [
        button("text", "Fermer", () => dialog.close()),
        draft.found?.photos > 0 && draft.target && button("main", "Importer", start),
    ].filter(Boolean));

    const update = () => {
        const status = home.google;
        const [text] = googleSummary();
        progress.replaceChildren(...[
            status.running ? el("div.waiting", {}, el("span.spinner"), text) : !status.failures.length && el("p", {}, text),
            status.running && !status.preparing && status.total > 0 && el("progress", { max: status.total, value: status.bytes, "aria-label": "Avancement" }),
            status.failures.map(({ name, message }) => el("p.error", {}, (name ? name + " : " : "") + message)),
            status.running ? button("text", "Mettre en pause", () => attempt(() => call("google.stop")), "close")
                : button("tonal", "Continuer maintenant", () => attempt(() => call("google.run")), "sync"),
        ].flat().filter(Boolean));
    };
    const active = () => {
        dialog.show("Importer Google Photos", [
            progress,
            el("p", {}, "De : " + pathText(home.google.source)),
            el("p", {}, "Vers : " + pathText(home.google.target)),
            el("p.soft", {}, "Ne supprimez pas encore les fichiers .zip, ni les photos de Google Photos. "
                + (onPhone() ? "L'importation continue en arrière-plan, en Wi-Fi seulement. Branchez le téléphone si vous avez beaucoup de photos."
                    : "L'importation avance quand MesDrives est ouvert et reprend toute seule à la prochaine ouverture.")),
        ], [button("text", "Abandonner", end), button("main", "Fermer", () => dialog.close())]);
        update();
    };
    const finished = () => {
        const { copied, known, damaged, bad, target } = home.google;
        dialog.show("Importation terminée", [
            el("p", {}, plural(copied, "%d photo ou vidéo a été copiée", "%d photos et vidéos ont été copiées") + " dans " + pathText(target) + "."),
            known > 0 && el("p", {}, plural(known, "%d y était déjà.", "%d y étaient déjà.")),
            damaged > 0 && el("p.error", {}, plural(damaged, "%d fichier est abîmé dans le .zip et n'a pas été copié :", "%d fichiers sont abîmés dans les .zip et n'ont pas été copiés :")),
            damaged > 0 && el("ul.plain", {}, bad.map(name => el("li", {}, name))),
            damaged > 0 && el("p", {}, "Téléchargez de nouveau les fichiers de Google, puis recommencez : seul ce qui manque sera copié."),
            el("p", {}, "Avant de supprimer quoi que ce soit dans Google Photos, ouvrez quelques photos d'années différentes dans MesDrives"
                + (placeOf(target)?.kind === "common" ? " et attendez que le dossier commun soit à jour dans tous ses clouds." : ".")),
        ].filter(Boolean), [button("text", "Nouvelle importation", end), button("main", "Fermer", () => dialog.close())]);
    };
    const show = () => {
        // The steps start at the top, and nothing moves after choosing something.
        const scroll = dialog.element.scrollTop;
        const isSetup = !home.google?.active && !home.google?.finished;
        isSetup ? setup() : home.google.active ? active() : finished();
        dialog.element.scrollTop = isSetup ? scroll : 0;
    };

    googleDialog = old => {
        // Don't replace what the user is typing or choosing.
        if (old?.active !== home.google.active) {
            dialog.locked || show();
        } else if (home.google.active) {
            update();
        }
    };
    dialog.onclose = () => {
        googleDialog = null;
        view.page === "settings" && !searching ? renderSettings() : render();
    };
    show();
}
