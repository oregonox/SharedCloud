// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// The common folders, which are kept in several clouds, see common.go. The first one
// has an empty ID.

const COMMON_NAME = "Commun";

const commonOf = id => home.commons.find(group => group.id === id);
const shownCommon = () => view.page === "common" ? commonOf(view.id) : null;
const commonTitle = group => group.name === COMMON_NAME ? "Dossier commun" : "Dossier commun « " + group.name + " »";

// Only the ones that can be opened right now.
const commonPlaces = () => home.commons.filter(group => group.files)
    .map(group => ({ id: group.files, name: group.name, kind: "common", group: group.id }));

// The page that shows a folder.
function pageOf(dir) {
    const group = home.commons.find(({ files }) => files && files === dir);
    return group ? { page: "common", id: group.id } : { page: "dir", id: dir };
}

const inWords = list => list.length > 1 ? list.slice(0, -1).join(", ") + " et " + list.at(-1) : list[0] ?? "";

// Returns what happens with the folder and whether that's a problem.
function commonSummary(group) {
    const { clouds, running, waiting, dirty, lost, deleting } = group;
    const failed = clouds.filter(cloud => cloud.error);
    if (deleting) {
        return ["Suppression pas terminée. Il reste dans : " + clouds.map(cloud => cloud.name).join(", "), true];
    } else if (lost) {
        return ["L'original de ce dossier est dans un cloud qui n'est plus connecté" + (lost === "?" ? "." : " : reconnectez-le sous le nom « " + lost + " »."), true];
    } else if (running) {
        return [clouds.some(cloud => cloud.main && cloud.name === running) ? "Vérification…" : "Copie vers " + running + "…", false];
    } else if (failed.length) {
        return ["Copie incomplète : " + failed.map(cloud => cloud.name).join(", "), true];
    } else if (waiting && dirty) {
        return [waiting === "wifi" ? "En attente du Wi-Fi" : "En attente d'Internet", false];
    } else if (clouds.length < 2) {
        return ["Dans un seul cloud pour le moment : il n'y a pas de copie.", false];
    } else if (dirty || clouds.some(cloud => !cloud.main && !cloud.lastSuccess)) {
        return ["Copies en attente", false];
    }
    return [plural(clouds.length, "À jour dans %d cloud", "À jour dans %d clouds") + " : " + clouds.map(cloud => cloud.name).join(", "), false];
}

let commonDialog = null;

function showCommon(id) {
    const group = commonOf(id);
    if (!group) {
        return commonDialog?.dialog.close();
    }
    if (!commonDialog) {
        const dialog = new Dialog();
        commonDialog = { dialog, id };
        dialog.done.then(() => commonDialog = null);
    }
    const { dialog } = commonDialog;
    const { clouds, running, bytes, lost, deleting } = group;
    const state = cloud => cloud.error ? el("span.error", {}, cloud.error)
        : deleting ? "Pas encore supprimé"
            : cloud.leaving ? "Copie à supprimer"
                : running === cloud.name ? cloud.main ? "Vérification…" : "Copie en cours : " + (formatSize(bytes) || "0 octet")
                    : cloud.main ? "Original"
                        : cloud.lastSuccess ? "Copie à jour : " + timeFormat.format(cloud.lastSuccess) : "Pas encore copié";
    const then = action => () => {
        dialog.close();
        action();
    };
    dialog.show(commonTitle(group), [
        (lost || deleting) && el("p.warning", {}, commonSummary(group)[0] + (deleting ? ". Touchez « Supprimer… » pour réessayer." : "")),
        clouds.map(cloud => el("div", {}, el("b", {}, cloud.name), el("p.soft", {}, state(cloud)))),
        !deleting && !lost && [
            group.later && el("p.soft.small", {}, "Les clouds connectés plus tard recevront aussi une copie."),
            button("tonal", "Choisir les clouds", then(() => chooseClouds(id)), "cloud"),
            button("tonal", "Vérifier mes clés", then(() => checkKeys(id)), "check"),
            el("p.soft.small", {}, "Modifiez ce dossier depuis MesDrives, pas dans les copies. Un fichier remplacé ou supprimé reste 30 jours dans le dossier « Corbeille » des copies. " + (onPhone()
                ? "Les copies continuent même si vous quittez MesDrives." : "Les copies se font tant que MesDrives est ouverte.")),
            onPhone() && el("label.check", {}, el("input", { type: "checkbox", checked: home.device.wifiOnly, onchange: event => attempt(async () => {
                home.device.wifiOnly = event.target.checked;
                await call("device.wifiOnly", { enabled: event.target.checked });
            }) }), "Copier seulement en Wi-Fi"),
        ],
    ].flat(2), [
        button("text.warn", "Supprimer…", then(() => removeCommon(id))),
        !deleting && !lost && (running
            ? button("text", "Arrêter", () => attempt(() => call("common.stop")))
            : button("text", "Copier maintenant", () => attempt(() => call("common.sync")))),
        button("main", "Fermer", () => dialog.close()),
    ].filter(Boolean));
}

// Either only forget the folder or really delete it.
function removeCommon(id) {
    const group = commonOf(id);
    const dialog = new Dialog();
    const clouds = group.clouds.map(cloud => cloud.name);
    const choice = (title, text, iconName, onclick) => el("button.tonal.explained", { type: "button", onclick }, icon(iconName),
        el("span", {}, el("b", {}, title), el("span.soft.small", {}, text)));

    const forget = () => dialog.show("Retirer « " + group.name + " » de l'appli ?", [
        el("p", {}, "Les fichiers restent dans " + inWords(clouds) + ", mais ils ne seront plus copiés depuis " + thisDevice() + "."),
        el("p", {}, "Pour les revoir ici, il faudra vos deux mots de passe."),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("danger", "Retirer", () => dialog.run(async () => {
            await call("common.remove", { id });
            forgetChecked(id);
            dialog.close();
            await connectionsChanged();
        })),
    ]);

    const confirm = () => {
        const isInside = target => group.files && target && (target === group.files || inside(target, group.files));
        const understood = el("input", { type: "checkbox", onchange: () => remove.disabled = !understood.checked });
        const remove = button("danger", "Tout supprimer", () => dialog.run(async () => {
            const { failures, kept } = await call("common.delete", { id });
            failures.length || forgetChecked(id);
            await connectionsChanged();
            dialog.show(failures.length ? "Suppression pas terminée" : "Dossier supprimé", [
                failures.length ? el("p", {}, "Ces clouds ont encore le dossier. Il reste dans la liste pour que vous puissiez réessayer.")
                    : el("p", {}, "« " + group.name + " » n'existe plus dans " + inWords(clouds) + "."),
                failures.map(({ name, message }) => el("p.error", {}, name + " : " + message)),
                kept.length > 0 && el("p", {}, "Le dossier « " + group.folder + " » de " + inWords(kept) + " contenait aussi autre chose, qui n'a pas été touché."),
            ].flat(), [
                failures.length > 0 && button("text", "Réessayer", confirm),
                button("main", "Fermer", () => dialog.close()),
            ].filter(Boolean));
        }));
        remove.disabled = true;
        dialog.show("Supprimer « " + group.name + " » partout ?", [
            el("p.warning", {}, "Tous les fichiers de ce dossier sont supprimés dans : " + clouds.join(", ") + ". Les copies et leur corbeille aussi."),
            el("p", {}, "Selon le cloud, ils vont d'abord dans sa corbeille ou sont supprimés définitivement. Vos autres dossiers ne sont pas touchés."),
            isInside(home.backup?.enabled && home.backup.target) && el("p.warning", {}, "La sauvegarde des photos utilise ce dossier : elle s'arrêtera."),
            el("p", {}, "Si " + otherDevice() + " utilise aussi ce dossier, retirez-le ensuite là-bas."),
            el("label.check", {}, understood, "Je comprends que ces fichiers seront supprimés de tous ces clouds."),
        ], [button("text", "Annuler", () => dialog.close()), remove]);
    };

    if (group.deleting) {
        return confirm();
    }
    dialog.show("Supprimer « " + group.name + " »", el("div.choices", {},
        choice("Retirer de l'appli", "Les fichiers restent dans vos clouds.", "close", forget),
        !group.lost && choice("Supprimer dans tous les clouds", "L'original et toutes les copies sont supprimés.", "delete", confirm)),
    [button("text", "Annuler", () => dialog.close())]);
}

const laterCheck = checked => el("input", { type: "checkbox", checked });
const laterLabel = input => el("label.check", {}, input, "Copier aussi dans les clouds que je connecterai plus tard");

// Change which clouds have a copy.
function chooseClouds(id) {
    const group = commonOf(id);
    const dialog = new Dialog();
    const main = group.clouds.find(cloud => cloud.main)?.name;
    const used = group.clouds.filter(cloud => !cloud.main).map(cloud => cloud.name);
    const chosen = new Set(group.clouds.filter(cloud => !cloud.leaving).map(cloud => cloud.name));
    const later = laterCheck(group.later);

    const save = purge => dialog.run(async () => {
        try {
            await call("common.clouds", { id, clouds: [...chosen], later: later.checked, purge });
        } finally {
            await connectionsChanged();
        }
        dialog.close();
        toast("Clouds de « " + group.name + " » enregistrés.");
    });

    const askCopies = removed => {
        let purge = false;
        const option = (value, title, text) => el("label.check.choice", {},
            el("input", { type: "radio", name: "purge", checked: value === purge, onchange: () => purge = value }),
            el("span", {}, title, el("p.soft.small", {}, text)));
        dialog.show(removed.length > 1 ? "Que faire de ces copies ?" : "Que faire de la copie dans " + removed[0] + " ?", [
            el("p", {}, "MesDrives ne copie plus « " + group.name + " » dans " + inWords(removed) + ". L'original dans " + main + " n'est pas touché."),
            option(false, "La garder comme elle est", "Elle n'est plus mise à jour. Si vous reprenez ce cloud plus tard, les fichiers supprimés entre-temps reviendront."),
            option(true, "La supprimer de ce cloud", "Libère la place dans " + inWords(removed) + "."),
        ], [
            button("text", "Retour", choose),
            button("main", "Enregistrer", () => save(purge)),
        ]);
    };

    const choose = () => dialog.show("Clouds de « " + group.name + " »", [
        el("p", {}, "Cochez les clouds qui gardent ce dossier."),
        [main, ...used, ...group.others].map(name => el("label.check.choice", {},
            el("input", { type: "checkbox", checked: chosen.has(name), disabled: name === main,
                onchange: event => event.target.checked ? chosen.add(name) : chosen.delete(name) }),
            el("span", {}, name, name === main && el("p.soft.small", {}, "Original : c'est ici que vous travaillez")))),
        laterLabel(later),
    ].flat(), [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Enregistrer", () => {
            const removed = used.filter(name => !chosen.has(name));
            removed.length ? askCopies(removed) : save(false);
        }),
    ]);
    choose();
}

let commonTimer = 0;

function commonChanged(all) {
    const places = list => JSON.stringify(list.map(({ id, name, files }) => [id, name, files]));
    const wasRunning = home.commons.some(group => group.running);
    const isRunning = all.some(group => group.running);
    if (wasRunning && !isRunning) {
        // The folders of new copies have to be hidden.
        const before = home.hidden.length;
        refreshHome().then(() => home.hidden.length !== before && view.page !== "settings" && !searching && load(), () => {});
    }
    const isOther = places(home.commons) !== places(all);
    home.commons = all;
    clearTimeout(commonTimer);
    if (isRunning) {
        // Nothing tells how much was copied, so ask from time to time.
        commonTimer = setTimeout(async () => commonChanged(await call("common.status")), 1500);
    }
    if (commonDialog) {
        showCommon(commonDialog.id);
    }
    if (isOther) {
        render();
    } else if (view.page === "settings" && !searching) {
        renderSettings();
    } else if ($("common-card")) {
        const card = hints().find(card => card.id === "common-card");
        card && $("common-card").replaceWith(card);
    }
}

// Create a folder or use one that another device has created.
async function setupCommon() {
    const waiting = toast("Vérification de vos clouds…", 0);
    const clouds = await attempt(() => call("setup.commonClouds"));
    waiting.remove();
    if (!clouds) {
        return;
    }
    const dialog = new Dialog();
    if (!clouds.length) {
        dialog.show("Dossier commun", el("p", {}, "Connectez d'abord un cloud."), [button("main", "Fermer", () => dialog.close())]);
        return;
    }
    const failed = clouds.filter(cloud => cloud.error);
    if (failed.length === clouds.length) {
        dialog.show("Aucun cloud ne répond", failed.map(({ cloud, error }) => el("p", {}, el("b", {}, cloud), " : " + error)),
            [button("text", "Fermer", () => dialog.close()), button("main", "Réessayer", () => {
                dialog.close();
                setupCommon();
            })]);
        return;
    }

    const isUsed = name => home.commons.some(group => group.name.toLowerCase() === name.toLowerCase());
    const found = [...new Set(clouds.flatMap(cloud => cloud.found))].filter(name => !isUsed(name));
    const has = (cloud, name) => cloud.found.includes(name);
    const chosen = new Set(clouds.map(cloud => cloud.cloud));
    const later = laterCheck(true);
    let laterChosen = false;
    later.onchange = () => laterChosen = true;
    const name = field("Nom du dossier", { value: isUsed(COMMON_NAME) ? "" : COMMON_NAME, maxLength: 40, placeholder: "Par exemple : Photos", oninput: () => update(true) });
    const original = el("select", { onchange: () => update() });
    const note = el("div.paragraphs");
    const typed = () => name.input.value.trim();
    const settings = () => ({ name: typed(), cloud: original.value, clouds: [...chosen], later: later.checked });

    // What is shown depends on the other choices.
    const update = (isNew = false) => {
        dialog.error && dialog.fail("");
        const possible = clouds.filter(cloud => chosen.has(cloud.cloud) && !cloud.error);
        const existing = clouds.filter(cloud => chosen.has(cloud.cloud) && has(cloud, typed()));
        const current = !isNew && possible.find(cloud => cloud.cloud === original.value)
            || possible.find(cloud => has(cloud, typed())) || possible[0];
        original.replaceChildren(...possible.map(({ cloud }) => el("option", { value: cloud, selected: cloud === current?.cloud }, cloud)));
        note.replaceChildren(...[
            existing.length > 0 && el("p.warning", {}, "Un dossier « " + typed() + " » existe déjà dans : " + existing.map(cloud => cloud.cloud).join(", ")
                + ". Ses fichiers seront repris. Il faudra ses deux mots de passe s'il est chiffré par MesDrives. Si " + otherDevice()
                + " l'utilise, choisissez le même original que là-bas. Sinon, chaque appareil remplacerait les changements de l'autre."),
        ].filter(Boolean));
    };

    // The folders with the lost passwords are kept under another name.
    const startAgain = chosenSettings => () => {
        const folder = "MesDrives" + (chosenSettings.name === COMMON_NAME ? "" : " - " + chosenSettings.name) + " (ancien)";
        dialog.show("Repartir avec de nouveaux mots de passe ?", [
            el("p", {}, "MesDrives crée un nouveau dossier commun. L'ancien reste dans vos clouds sous le nom « " + folder + " » : rien n'est supprimé, mais ses fichiers chiffrés ne s'ouvrent qu'avec leurs mots de passe."),
            el("p.warning", {}, "Si " + otherDevice() + " utilise encore l'ancien dossier, ne continuez pas : exportez plutôt la configuration de cet appareil, puis importez-la ici."),
        ], [
            button("text", "Annuler", () => dialog.close()),
            button("main", "Continuer", () => dialog.run(async () => passwordStep(dialog, await call("setup.common", { ...chosenSettings, fresh: true }), chosenSettings))),
        ]);
    };

    update(true);
    dialog.show("Nouveau dossier commun", [
        el("p", {}, "Le même dossier, gardé dans plusieurs de vos clouds. MesDrives le chiffre avant l'envoi, sauf sur Filen qui le fait déjà."),
        found.length > 0 && el("div.choices", {}, el("p.soft.small", {}, "Déjà dans vos clouds, par exemple depuis " + otherDevice() + " :"),
            found.map(folder => button("tonal", folder, () => {
                name.input.value = folder;
                update(true);
            }, "sync"))),
        name.element,
        el("b", {}, "Dans quels clouds ?"),
        clouds.map(({ cloud, encrypted, error }) => el("label.check.choice", {},
            el("input", { type: "checkbox", checked: true, onchange: event => {
                event.target.checked ? chosen.add(cloud) : chosen.delete(cloud);
                if (!laterChosen) {
                    later.checked = chosen.size === clouds.length;
                }
                update();
            } }),
            el("span", {}, cloud, error ? el("p.small.error", {}, "Ne répond pas : " + error + " Il recevra sa copie quand il répondra.")
                : el("p.soft.small", {}, encrypted ? "Pas de chiffrement en plus, ce cloud chiffre déjà vos fichiers" : "Chiffré par MesDrives avant l'envoi")))),
        laterLabel(later),
        el("label.field", {}, "Cloud qui garde l'original", original, el("span", {}, "Vous travaillez dans celui-ci. Les autres en reçoivent une copie.")),
        note,
    ].flat(), [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Continuer", () => dialog.run(async () => {
            const values = settings();
            if (!values.name) {
                throw new Error("Donnez un nom à ce dossier.");
            } else if (isUsed(values.name)) {
                throw new Error("Il y a déjà un dossier commun avec ce nom.");
            } else if (!values.cloud) {
                throw new Error(chosen.size ? "Les clouds choisis ne répondent pas." : "Choisissez au moins un cloud.");
            }
            passwordStep(dialog, await call("setup.common", values), values, startAgain(values));
        })),
    ]);
}
