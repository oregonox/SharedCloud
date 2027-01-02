// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

const CLOUD_TYPES = {
    drive: { name: "Google Drive", setup: options => setupGoogle(options) },
    kdrive: { name: "kDrive", setup: options => setupKdrive(options) },
    filen: { name: "Filen", setup: options => setupFilen(options) },
};
const usages = new Map();

function entry(iconName, title, text, ...actions) {
    return el("div.entry", {}, icon(iconName), el("div", {}, el("b", {}, title), text && el("p", {}, text)), actions);
}

function usageText(name) {
    const usage = usages.get(name);
    if (typeof usage === "string" || !usage) {
        return usage ?? "";
    }
    if (usage.free !== null && usage.total) {
        return formatSize(Math.max(0, usage.total - usage.free)) + " sur " + formatSize(usage.total);
    }
    return usage.used === null ? "" : formatSize(usage.used) + " utilisés";
}

// Android asks for the access, so this only shows what it allows.
function accessDialog() {
    const dialog = new Dialog();
    const change = (method, input) => dialog.run(async () => {
        await call(method, input);
        await refreshHome();
        show();
        load();
    });
    const show = () => dialog.show("Fichiers du téléphone", [
        el("p", {}, "Avec l'accès à tout le téléphone, MesDrives montre tous vos fichiers à côté de ceux de vos clouds. Rien n'est envoyé sans votre demande."),
        button(home.device.access ? "text" : "main", home.device.access ? "Retirer l'accès à tout" : "Donner accès à tout le téléphone",
            () => change("device.accessAll"), "phone"),
        el("p", {}, "Ou choisissez seulement certains dossiers :"),
        home.places.filter(p => p.kind === "folder").map(p => el("div.secret", {}, icon("folder"), el("span.grow", {}, p.name),
            button("text", "Retirer", () => change("device.removeFolder", { id: p.id })))),
        button("tonal", "Choisir un dossier", () => change("device.addFolder"), "add"),
    ].flat(), [button("text", "Fermer", () => dialog.close())]);
    show();
    return dialog.done;
}

// A whole line that opens something.
function linkEntry(iconName, title, text, action, id) {
    return el("button.entry", { type: "button", onclick: action }, icon(iconName),
        el("span.grow", {}, el("b", {}, title), text && el("span.details", id ? { id } : {}, text)), icon("chevron"));
}

const entryGroup = (title, ...entries) => el("section", {}, title && el("h2", {}, title), el("div.group", {}, entries.flat().filter(Boolean)));

// The parts of the settings. Small screens show them one at a time, and large ones
// next to the menu. What is in "clouds" is above the menu on small screens.
const SETTINGS = {
    clouds: { title: "Mes clouds", icon: "cloud", text: () => "État et place", content: () => [settingsStatus(), cloudSettings()] },
    vaults: { title: "Dossiers chiffrés", icon: "lock", text: () => encryptedFolders().map(([, name]) => name).join(", ") || "Créer, vérifier mes clés", content: () => vaultSettings() },
    photos: { title: "Photos", icon: "image", text: () => "Sauvegarde, dossiers affichés", content: () => photoSettings() },
    space: { title: "Libérer de la place", icon: "broom", text: () => "Gros fichiers, doublons" + (onPhone() ? ", corbeille" : ""), content: () => [entryGroup(null, cleanSettings())] },
    files: { title: "Fichiers et recherche", icon: "search", text: () => "Hors connexion, documents", content: () => fileSettings() },
    device: { title: () => onPhone() ? "Ce téléphone" : "Ce PC", icon: () => onPhone() ? "phone" : "desktop",
        text: () => onPhone() ? "Accès aux fichiers, verrouillage" : "Importer, exporter mes réglages", content: () => deviceSettings() },
    help: { title: "Aide", icon: "file", text: () => "Guide, version", content: () => helpSettings() },
};
const valueOf = value => typeof value === "function" ? value() : value;

// The part that was opened on a small screen, if any.
const settingsPart = () => view.page === "settings" && !searching && compact.matches && view.id !== "clouds" && SETTINGS[view.id] ? view.id : null;
let settingsScroll = 0;

// Like other parts of a page, these are not remembered as pages of their own.
function showSettingsPart(id) {
    if (view.page === "settings" && !settingsPart()) {
        settingsScroll = $("content").scrollTop;
    }
    const isMenu = document.activeElement?.closest(".settings-menu");
    go({ page: "settings", ...id && { id } }, false);
    $("content").scrollTop = id ? 0 : settingsScroll;
    isMenu && $("content").querySelector(".settings-menu [aria-current]")?.focus({ focusVisible: false });
}

// What works and what needs attention.
function settingsStatus() {
    const card = (kind, iconName, title, text, ...actions) => el("div.status" + kind, {}, icon(iconName),
        el("div.grow", {}, el("b", {}, title), text && el("p", {}, text)), actions);
    const cards = [];
    const backup = home.backup;
    if (backup?.enabled) {
        const [text, isBad] = backupSummary();
        const isDone = !isBad && !backup.running && !backup.waiting && backup.lastSuccess;
        cards.push(isBad ? card(".bad", "cloud-off", "Photos pas toutes sauvegardées", text, button("", "Voir", showBackup))
            : isDone ? card(".good", "check", "Photos sauvegardées", "Dernière vérification : " + timeFormat.format(backup.lastSuccess) + ".")
            : card("", "sync", "Sauvegarde des photos", text));
    }
    for (const group of home.commons) {
        const [text, isBad] = commonSummary(group);
        isBad && cards.push(card(".bad", "sync", commonTitle(group), text, button("", "Voir", () => showCommon(group.id))));
    }
    if (home.google?.active) {
        const [text, isBad] = googleSummary();
        cards.push(card(isBad ? ".bad" : "", "download", "Importation de Google Photos", text, button("", "Voir", showGoogle)));
    }
    const unknown = encryptedFolders().filter(([id]) => !checkedKeys()[id]).map(([, name]) => name);
    if (unknown.length) {
        cards.push(card(".warn", "lock", "Vos clés sont-elles notées\u00a0?", "À vérifier : " + unknown.join(", ") + ".", button("", "Vérifier", () => checkKeys())));
    }
    return el("div.statuses", { id: "settings-status" }, cards);
}

function updateSettingsStatus() {
    $("settings-status")?.replaceWith(settingsStatus());
}

function manageConnection(place, event) {
    const type = CLOUD_TYPES[place.type];
    const { right, bottom } = event.currentTarget.getBoundingClientRect();
    openMenu(right - 230, bottom, [
        ["Ouvrir", "folder", () => go({ page: "dir", id: place.id })],
        type && ["Se reconnecter", "sync", () => type.setup({ reconnect: place.name })],
        ["Renommer", "edit", () => renameConnection(place)],
        place.kind === "vault" && ["Vérifier mes clés", "check", () => checkKeys(place.name)],
        "-",
        ["Retirer de l'appli", "delete", () => deleteConnection(place), "warn"],
    ]);
}

const cloudChoices = () => [
    ["Google Drive", "Connexion avec votre compte Google.", setupGoogle],
    ["kDrive", "Connexion avec votre compte Infomaniak.", setupKdrive],
    ["Filen", "Connexion avec votre e-mail et votre mot de passe.", setupFilen],
];

function addCloud() {
    const dialog = new Dialog();
    dialog.show("Ajouter un cloud", el("div.choices", {}, cloudChoices().map(([name, text, setup]) =>
        el("button.tonal.explained", { type: "button", onclick: () => {
            dialog.close();
            setup();
        } }, icon("cloud"), el("span", {}, el("b", {}, name), el("span", {}, text))))),
    [button("text", "Annuler", () => dialog.close())]);
}

function cloudSettings() {
    const clouds = home.places.filter(p => p.kind === "cloud");
    if (!clouds.length) {
        return entryGroup("Connecter un cloud",
            cloudChoices().map(([name, text, setup]) => linkEntry("cloud", name, text, () => setup())),
            linkEntry(onPhone() ? "desktop" : "phone", "Importer la configuration", "Reprend les connexions de " + otherDevice() + ".", importConfig));
    }
    return entryGroup("Mes clouds", clouds.map(place => {
        const usage = usages.get(place.name);
        const used = usage?.total && usage.free !== null ? Math.min(1, Math.max(0, 1 - usage.free / usage.total)) : null;
        const bar = used !== null && el("span.bar" + (used > .9 ? ".full" : ""), {}, el("span"));
        bar && (bar.firstChild.style.width = Math.round(used * 100) + "%");
        const type = CLOUD_TYPES[place.type]?.name ?? place.type;
        // An error can be a long text.
        const isError = typeof usage === "string" && usage;
        return el("button.entry.cloud", { type: "button", onclick: event => manageConnection(place, event) }, icon("cloud"),
            el("span.grow", {}, el("span.names", {}, el("b", {}, place.name),
                el("span.details", {}, [!place.name.startsWith(type) && type, used > .9 && "Presque plein", !isError && usageText(place.name)].filter(Boolean).join(" · "))),
            bar, isError && el("span.details.bad", {}, usage)), icon("chevron"));
    }), el("button.entry.add", { type: "button", onclick: addCloud }, icon("add"), el("b", {}, "Ajouter un cloud")));
}

function vaultSettings() {
    const vaults = home.places.filter(p => p.kind === "vault");
    return [
        home.commons.length + vaults.length > 0 && entryGroup("Mes dossiers chiffrés",
            home.commons.map(group => linkEntry("sync", commonTitle(group), commonSummary(group)[0], () => showCommon(group.id))),
            vaults.map(p => linkEntry("lock", p.name, "Dans " + (p.wrapped ?? "").replace(":", " / "), event => manageConnection(p, event)))),
        entryGroup("Créer",
            linkEntry("sync", home.commons.length ? "Un autre dossier commun" : "Dans plusieurs clouds (dossier commun)",
                "Le même dossier, copié dans les clouds que vous choisissez. MesDrives le chiffre, sauf sur Filen qui le fait déjà.", setupCommon),
            linkEntry("lock", "Dans un seul cloud", "Un dossier chiffré à part, sur Google Drive ou kDrive.", () => setupVault())),
        home.commons.length > 0 && entryGroup("Entre vos appareils", linkEntry("star", "Albums et favoris", "Les mêmes sur tous vos appareils.", showDevices)),
        encryptedFolders().length > 0 && entryGroup("Sécurité", linkEntry("check", "Vérifier mes clés", keysSummary(), () => checkKeys())),
    ];
}

function photoSettings() {
    const memories = home.prefs.memories !== false;
    return [
        entryGroup("Affichage",
            linkEntry("folder", "Dossiers de Mes photos", photoChoiceSummary(), showPhotoChoice),
            el("label.entry", {}, icon("album"), el("span.grow", {}, el("b", {}, "Souvenirs"),
                el("span.details", {}, "Le même jour, les années passées, en haut de la page Photos.")),
            el("input.switch", { type: "checkbox", role: "switch", checked: memories, onchange: event => showMemories(event.target.checked) }))),
        entryGroup("Mettre à l'abri",
            linkEntry("sync", "Sauvegarde des photos", backupSummary()[0], showBackup, "backup-summary"),
            linkEntry("download", "Importer Google Photos", googleSummary()[0], showGoogle, "google-summary")),
        entryGroup("Avancé", linkEntry("image", "Miniatures", thumbsSummary(), showThumbs, "thumbs-summary")),
    ];
}

const fileSettings = () => [entryGroup(null,
    linkEntry("offline", "Fichiers hors connexion", offlineSummary(), showOffline, "offline-summary"),
    linkEntry("search", "Chercher dans le contenu", contentSummary(), showContents, "contents-summary"),
    linkEntry("link", "Liens de partage", "Voir et arrêter les liens que vous avez créés.", showPublicLinks))];

const deviceSettings = () => [
    onPhone() && entryGroup(null,
        linkEntry("phone", "Fichiers du téléphone", home.device.access ? "Accès à tout le téléphone."
            : home.places.some(p => p.kind === "folder") ? "Accès à certains dossiers." : "Aucun accès pour le moment.", accessDialog),
        linkEntry("lock", "Sécurité et réglages", "Verrouillage, notifications, mode avancé, ancien affichage.", () => attempt(() => call("device.settings")))),
    entryGroup("Utiliser MesDrives sur un autre appareil",
        linkEntry("download", "Exporter la configuration", "Enregistre les connexions de " + thisDevice() + " dans un fichier protégé par un mot de passe.", exportConfig),
        linkEntry(onPhone() ? "desktop" : "phone", "Importer la configuration", "Reprend toutes les connexions d'un autre appareil, depuis le fichier que MesDrives y a exporté.", importConfig)),
];

const helpSettings = () => [entryGroup(null,
    linkEntry("file", "Guide", "Explications et réponses aux questions courantes.", () => attempt(() => call("guide"))),
    entry("cloud", "MesDrives " + (home.device.version ?? ""), "Basé sur RSAF, logiciel libre d'Andrew Gunnerson (GPL-3.0), qui utilise rclone."
        + (onPhone() ? "" : " L'affichage utilise Wails (MIT).")))];

function renderSettings() {
    const small = compact.matches;
    const opened = small ? settingsPart() : SETTINGS[view.id] ? view.id : "clouds";
    const menuEntry = ([id, part]) => {
        const button = linkEntry(valueOf(part.icon), valueOf(part.title), part.text(), () => showSettingsPart(id));
        button.firstChild.replaceWith(el("span.spot." + id, {}, icon(valueOf(part.icon))));
        !small && id === opened && button.setAttribute("aria-current", "page");
        return button;
    };
    const menu = () => el("nav.settings-menu", { "aria-label": "Réglages" }, entryGroup(small ? "Réglages" : null,
        Object.entries(SETTINGS).filter(([id]) => !small || id !== "clouds").map(menuEntry)));
    const content = id => SETTINGS[id].content().flat().filter(Boolean);

    $("toolbar").replaceChildren();
    const scroll = $("content").scrollTop;
    $("content").replaceChildren(el("div.settings", {}, [
        home.broken && el("div.settings-part", {}, hints()),
        small ? el("div.settings-part", {}, opened ? content(opened) : [...content("clouds"), menu()])
            : [menu(), el("div.settings-part", {}, opened !== "clouds" && el("h1", {}, valueOf(SETTINGS[opened].title)), content(opened))],
    ].flat().filter(Boolean)));
    $("content").scrollTop = scroll;

    if (home.contents.length && !contentStatus) {
        call("contents").then(contentsChanged, () => {});
    }
    if (!thumbsStatus) {
        call("thumbs").then(thumbsChanged, () => {});
    }
    if (home.offline.length && !offlineStatus) {
        call("offline").then(offlineChanged, () => {});
    }
    for (const place of home.places.filter(p => p.kind === "cloud")) {
        if (!usages.has(place.name)) {
            usages.set(place.name, "");
            call("usage", { name: place.name }).then(usage => usages.set(place.name, usage), error => usages.set(place.name, error.message))
                .then(() => view.page === "settings" && !searching && renderSettings());
        }
    }
}

async function connectionsChanged() {
    usages.clear();
    photos = null;
    await refreshHome();
    if (view.page === "dir" && !placeOf(view.id) && !isLocal(view.id) || view.page === "common" && !shownCommon()) {
        return go({ page: "all" }, false);
    }
    render();
    load(true);
}

function renameConnection(place) {
    const dialog = new Dialog();
    const name = field("Nom", { value: place.name });
    dialog.show("Renommer la connexion", name.element, [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Renommer", () => dialog.run(async () => {
            await call("connection.rename", { from: place.name, to: name.input.value.trim() });
            dialog.close();
            await connectionsChanged();
        })),
    ]);
}

async function deleteConnection(place) {
    const lines = ["Vos fichiers restent dans le cloud. Seul l'accès depuis " + thisDevice() + " est retiré."];
    if (place.kind === "vault") {
        lines.push("Pour revoir ce dossier ici, il faudra ses deux mots de passe.");
    }
    const originals = home.commons.filter(group => group.clouds.some(cloud => cloud.main && cloud.name === place.name));
    if (originals.length) {
        lines.push("Attention : ce cloud garde l'original de : " + originals.map(commonTitle).join(", ") + ". Il ne sera plus accessible ici tant que vous ne reconnectez pas ce cloud sous le même nom.");
    }
    if (home.places.some(p => p.kind === "vault" && vaultCloud(p) === place.name)) {
        lines.push("Ses dossiers chiffrés ne s'ouvriront plus tant que vous ne reconnectez pas ce cloud sous le même nom.");
    }
    if (await confirmDialog("Retirer « " + place.name + " » ?", lines, "Retirer")) {
        await attempt(() => call("connection.delete", { name: place.name }));
        await connectionsChanged();
    }
}

// Connecting clouds.

async function setupDone(dialog, result, common) {
    dialog.onclose = null;
    await connectionsChanged();
    const group = common && home.commons.find(group => group.name === common.name);
    forgetChecked(common ? group?.id ?? "" : result.remote);
    if (group) {
        past = [];
        go({ page: "common", id: group.id }, false);
    }
    if (!dialog.element.isConnected) {
        return;
    }
    const copies = group?.clouds.filter(cloud => !cloud.main).map(cloud => cloud.name) ?? [];
    dialog.show(common ? "Le dossier « " + common.name + " » est prêt" : result.remote + " est prêt", [
        el("p", {}, common ? "Déposez-y vos fichiers" + (copies.length ? " : MesDrives les copie aussi dans " + inWords(copies) + "." : ".") : "Vos fichiers sont disponibles dans MesDrives."),
        result.canVault && el("p", {}, "Vous pouvez aussi y créer un dossier chiffré, que seul MesDrives peut lire."),
    ], [
        result.canVault && button("text", "Créer un dossier chiffré", () => {
            dialog.close();
            setupVault(result.remote);
        }),
        button("main", "Terminer", () => dialog.close()),
    ].filter(Boolean));
}

const nameField = (type, reconnect) => reconnect ? null
    : field("Nom de cette connexion (facultatif)", {}, "Utile si vous avez plusieurs comptes. Par exemple : " + type + " Travail");

let authDialog = null;

// The user signs in with the browser. This may take as long as it wants.
async function authorize(dialog, method, input, retry) {
    const status = el("p", {}, "Votre navigateur va s'ouvrir. Connectez-vous et acceptez, puis revenez ici.");
    dialog.show("Connexion dans le navigateur", [status, el("div.waiting", {}, el("span.spinner"), "En attente…")],
        [button("text", "Annuler", () => dialog.close())]);
    dialog.onclose = () => call("setup.cancel").catch(() => {});
    authDialog = { status };
    try {
        return await call(method, input);
    } catch (error) {
        if (dialog.element.isConnected) {
            retry(error);
        }
    } finally {
        authDialog = null;
        dialog.onclose = null;
    }
}

function authEvent({ url, failed }) {
    if (authDialog && failed) {
        authDialog.status.textContent = "Le navigateur ne s'est pas ouvert. Copiez cette adresse dans votre navigateur : " + url;
        authDialog.status.className = "error";
    }
}

function setupGoogle({ reconnect } = {}) {
    const dialog = new Dialog();
    const name = nameField("Google Drive", reconnect);
    const id = field("Identifiant client (facultatif)", {}, "Il se termine par .apps.googleusercontent.com.");
    const secret = field("Code secret du client (facultatif)", { type: "password" });
    const start = error => {
        dialog.show(reconnect ? "Se reconnecter à " + reconnect : "Google Drive", [
            el("p", {}, "La connexion se fait sur le site de Google. L'appli ne voit jamais votre mot de passe Google."),
            name?.element,
            !reconnect && el("p.soft.small", {}, "Recommandé : un identifiant client personnel. Sans lui, l'appli utilise celui de rclone, partagé et souvent saturé. Le guide " + (onPhone() ? "" : "Android ") + "explique comment en créer un gratuitement."),
            !reconnect && [id.element, secret.element],
        ].flat(), [
            button("text", "Annuler", () => dialog.close()),
            button("main", "Se connecter dans le navigateur", async () => {
                const result = await authorize(dialog, "setup.google", {
                    name: name?.input.value.trim(), reconnect,
                    clientId: id.input.value.trim(), clientSecret: secret.input.value.trim(),
                }, start);
                result && setupDone(dialog, result);
            }),
        ]);
        error && dialog.fail(error);
    };
    start();
}

function setupKdrive({ reconnect } = {}) {
    const dialog = new Dialog();
    const name = nameField("kDrive", reconnect);
    const start = error => {
        dialog.show(reconnect ? "Se reconnecter à " + reconnect : "kDrive", [
            el("p", {}, "La connexion se fait sur le site d'Infomaniak. L'appli ne voit jamais votre mot de passe Infomaniak."),
            name?.element,
        ], [
            button("text", "Annuler", () => dialog.close()),
            button("main", "Se connecter dans le navigateur", async () => {
                const result = await authorize(dialog, "setup.kdrive", { name: name?.input.value.trim(), reconnect }, start);
                if (result?.chooseDrive) {
                    chooseKdrive(dialog, result.drives ?? []);
                } else if (result) {
                    setupDone(dialog, result);
                }
            }),
        ]);
        error && dialog.fail(error);
    };
    start();
}

function chooseKdrive(dialog, drives) {
    const address = field("Adresse web de votre kDrive", {}, "L'adresse doit contenir /drive/ suivi d'un nombre.");
    let choice = drives[0]?.id;
    dialog.show("Quel kDrive ?", drives.length ? [
        el("p", {}, "Vous avez plusieurs kDrive. Lequel voulez-vous utiliser ?"),
        drives.map(drive => el("label.check.choice", {},
            el("input", { type: "radio", name: "drive", checked: drive.id === choice, onchange: () => choice = drive.id }), drive.name || drive.id)),
    ].flat() : [
        el("p", {}, "Votre kDrive n'a pas pu être configuré automatiquement. Ouvrez votre kDrive dans un navigateur, copiez l'adresse de la page et collez-la ici."),
        address.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Continuer", () => dialog.run(async () =>
            setupDone(dialog, await call("setup.kdriveChoose", { address: drives.length ? choice : address.input.value })))),
    ]);
}

function setupFilen({ reconnect } = {}) {
    const dialog = new Dialog();
    const name = nameField("Filen", reconnect);
    const email = field("E-mail", { type: "email" });
    const password = field("Mot de passe", { type: "password" });
    const code = field("Code de double authentification", { inputMode: "numeric" }, "Laissez vide si vous n'en utilisez pas. Il n'est pas conservé.");
    dialog.show(reconnect ? "Se reconnecter à " + reconnect : "Filen", [
        el("p", {}, "Votre mot de passe n'est jamais envoyé : Filen reçoit seulement votre e-mail et une clé calculée à partir du mot de passe. Les deux restent chiffrés sur " + thisDevice() + ", car ils servent à déchiffrer vos fichiers."),
        name?.element, email.element, password.element, code.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Se connecter", () => dialog.run(async () => setupDone(dialog, await call("setup.filen", {
            name: name?.input.value.trim(), reconnect,
            email: email.input.value.trim(), password: password.input.value, code: code.input.value,
        })))),
    ]);
}

// Encrypted folders.

async function setupVault(cloud) {
    const clouds = await attempt(() => call("setup.vaultClouds"));
    if (!clouds) {
        return;
    }
    const dialog = new Dialog();
    if (!clouds.length) {
        dialog.show("Dossier chiffré", el("p", {}, "Connectez d'abord Google Drive ou kDrive."), [button("main", "Fermer", () => dialog.close())]);
        return;
    }
    const select = el("select", {}, clouds.map(name => el("option", { value: name, selected: name === cloud }, name)));
    const folder = field("Nom du dossier", { value: "Coffre" });
    let existing = false;
    const option = (value, label, helper) => el("label.check.choice", {},
        el("input", { type: "radio", name: "existing", checked: value === existing, onchange: () => existing = value }),
        el("span", {}, label, helper && el("p.soft.small", {}, helper)));
    dialog.show("Dossier chiffré", [
        el("p", {}, "Le contenu et le nom des fichiers sont chiffrés sur " + thisDevice() + " avant l'envoi. Où placer le dossier chiffré ?"),
        el("label.field", {}, "Cloud", select),
        folder.element,
        option(false, "Créer un nouveau dossier chiffré"),
        option(true, "J'ai déjà un dossier chiffré", "Par exemple celui que vous avez créé sur " + otherDevice() + "."),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Continuer", () => dialog.run(async () => passwordStep(dialog,
            await call("setup.vault", { cloud: select.value, folder: folder.input.value.trim(), existing })))),
    ]);
}

// Either ask for the passwords of a folder or show the ones of a new folder.
function passwordStep(dialog, step, common = null, startAgain = null) {
    if (step.existing) {
        const password = field("Mot de passe 1", { type: "password" });
        const password2 = field("Mot de passe 2", { type: "password" });
        dialog.show("Mots de passe du dossier", [
            el("p", {}, "Saisissez les deux mots de passe sauvegardés à la création de ce dossier."),
            step.empty && el("p.warning", {}, "Ce dossier est vide : l'appli ne peut pas vérifier les mots de passe. Relisez-les avec soin. Avec une erreur, vos prochains fichiers seraient chiffrés avec un autre mot de passe que celui que vous avez sauvegardé."),
            password.element, password2.element,
            startAgain && button("text", "Je n'ai pas ces mots de passe", startAgain),
        ], [
            button("text", "Annuler", () => dialog.close()),
            button("main", "Ouvrir", () => dialog.run(async () => setupDone(dialog,
                await call("setup.open", { password: password.input.value, password2: password2.input.value }), common))),
        ]);
        return;
    }

    const protect = shown => call("secret.shown", { shown }).catch(() => {});
    const secret = (label, value) => el("div", {}, el("p.soft.small", {}, label),
        el("div.secret", {}, el("code", {}, value), button("text", "Copier", () => attempt(async () => {
            await call("secret.copy", { text: value });
            toast("Copié. Il sera effacé du presse-papiers dans une minute.");
        }), "copy")));
    const showPasswords = () => {
        protect(true);
        dialog.onclose = () => protect(false);
        const understood = el("input", { type: "checkbox", onchange: () => next.disabled = !understood.checked });
        const next = button("main", "Continuer", confirm);
        next.disabled = true;
        dialog.show("Sauvegardez ces deux mots de passe", [
            el("p.warning", {}, "Si vous perdez ces mots de passe, vos fichiers sont perdus définitivement. Personne ne pourra les récupérer : ni cette appli, ni Google, ni Infomaniak."),
            secret("Mot de passe 1", step.password), secret("Mot de passe 2", step.password2),
            el("p.soft.small", {}, "Enregistrez-les par exemple dans un gestionnaire de mots de passe. Ils ne seront plus affichés ensuite. Les captures d'écran sont bloquées pendant cette étape."),
            el("label.check", {}, understood, "J'ai sauvegardé les deux mots de passe et je comprends que leur perte est définitive."),
        ], [button("text", "Annuler", () => dialog.close()), next]);
    };
    const confirm = () => {
        protect(false);
        dialog.onclose = null;
        const last = field("4 derniers caractères du mot de passe 1", { maxLength: 4 });
        const last2 = field("4 derniers caractères du mot de passe 2", { maxLength: 4 });
        dialog.show("Vérifions la sauvegarde", [
            el("p", {}, "Pour vérifier la sauvegarde, saisissez les 4 derniers caractères de chaque mot de passe."),
            last.element, last2.element,
        ], [
            button("text", "Revoir les mots de passe", showPasswords),
            button("main", "Créer le dossier", () => dialog.run(async () => setupDone(dialog,
                await call("setup.create", { password: last.input.value.trim(), password2: last2.input.value.trim() }), common))),
        ]);
    };
    showPasswords();
}

// Losing the passwords means losing the files, so it must be possible to find out
// whether the saved ones are right. Nothing is stored except the day.

const encryptedFolders = () => [
    ...home.commons.filter(group => !group.deleting).map(group => [group.id, commonTitle(group)]),
    ...home.places.filter(place => place.kind === "vault").map(({ name }) => [name, name]),
].filter(Boolean);

const checkedKeys = () => home.prefs.checkedKeys ?? {};

// Another folder may have the same name later.
function forgetChecked(id = null) {
    const { [id]: old, ...others } = checkedKeys();
    (old || id === null) && savePrefs({ checkedKeys: id === null ? {} : others });
}

function keysSummary() {
    const missing = encryptedFolders().filter(([id]) => !checkedKeys()[id]);
    return missing.length ? "Avez-vous bien noté les deux mots de passe ? À vérifier : " + missing.map(([, name]) => name).join(", ") + "."
        : "Vérifiées le " + dateFormat.format(Math.min(...encryptedFolders().map(([id]) => checkedKeys()[id]))) + ".";
}

function checkKeys(first = null) {
    const dialog = new Dialog();
    const folders = encryptedFolders();
    const selected = first ?? folders.find(([id]) => !checkedKeys()[id])?.[0];
    const select = el("select", { "aria-label": "Dossier" }, folders.map(([id, name]) => el("option", { value: id, selected: id === selected }, name)));
    const password = field("Mot de passe 1", { type: "password" });
    const password2 = field("Mot de passe 2", { type: "password" });
    const hide = shown => call("secret.shown", { shown }).catch(() => {});
    const visible = el("input", { type: "checkbox", onchange: () => {
        hide(visible.checked);
        password.input.type = password2.input.type = visible.checked ? "text" : "password";
    } });
    dialog.onclose = () => visible.checked && hide(false);

    const ask = () => dialog.show("Vérifier mes clés", [
        el("p", {}, "Recopiez les deux mots de passe depuis l'endroit où vous les avez notés."),
        folders.length > 1 && el("label.field", {}, "Dossier", select),
        password.element, password2.element,
        el("label.check", {}, visible, "Afficher ce que j'écris"),
        el("p.soft.small", {}, "Tout se passe sur " + thisDevice() + " : rien n'est envoyé."),
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Vérifier", () => dialog.run(check)),
    ]);
    const check = async () => {
        const name = select.value;
        const result = await call("vault.check", { name, password: password.input.value, password2: password2.input.value });
        if (!result.first || !result.second) {
            throw new Error(result.swapped ? "Vous les avez inversés : le mot de passe 1 est à la place du 2. Corrigez votre note."
                : result.first ? "Le mot de passe 1 est bon, mais pas le mot de passe 2."
                    : result.second ? "Le mot de passe 2 est bon, mais pas le mot de passe 1."
                        : "Ce ne sont pas les bons mots de passe.");
        }
        savePrefs({ checkedKeys: { ...checkedKeys(), [name]: Date.now() } });
        view.page === "settings" && !searching && renderSettings();
        const next = encryptedFolders().find(([id]) => !checkedKeys()[id]);
        dialog.show("C'est bon", [
            el("p", {}, "Ce sont les deux bons mots de passe pour « " + folders.find(([id]) => id === name)[1] + " ». Gardez bien cette note : avec elle, vous pourrez rouvrir vos fichiers sur n'importe quel appareil."),
        ], [
            next && button("text", "Vérifier aussi « " + next[1] + " »", () => {
                dialog.close();
                checkKeys(next[0]);
            }),
            button("main", "Terminé", () => dialog.close()),
        ].filter(Boolean));
    };
    ask();
    dialog.element.querySelector(".body").append(el("details.help", {}, el("summary", {}, "Je ne les retrouve pas"),
        el("p", {}, "Rien n'est perdu tant que ce dossier s'ouvre sur " + thisDevice() + ". Ne retirez pas le dossier de l'appli. Copiez son contenu ailleurs, créez un nouveau dossier chiffré en notant bien ses deux mots de passe, puis remettez-y vos fichiers.")));
    return dialog.done;
}

// The configuration.

async function importConfig() {
    const name = await attempt(() => call("import.pick"));
    if (!name) {
        return;
    }
    const dialog = new Dialog();
    const password = field("Mot de passe du fichier", { type: "password" }, "Celui que vous avez choisi au moment de l'export.");
    const connected = home.places.some(p => p.kind === "cloud" || p.kind === "vault");
    dialog.show("Importer la configuration", [
        el("p", {}, "Fichier choisi : " + name),
        connected && el("p.warning", {}, "Toutes les connexions actuelles de " + thisDevice() + " seront remplacées par celles du fichier."),
        password.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Importer", () => dialog.run(async () => {
            await call("import", { password: password.input.value });
            forgetChecked();
            dialog.show("Connexions importées", el("p", {}, "Supprimez maintenant le fichier « " + name + " » de tous vos appareils : il donne accès à vos clouds."),
                [button("main", "Terminer", () => dialog.close())]);
            await connectionsChanged();
        })),
    ]);
}

function exportConfig() {
    const dialog = new Dialog();
    const password = field("Mot de passe", { type: "password" }, "Au moins 8 caractères.");
    const again = field("Confirmez le mot de passe", { type: "password" });
    dialog.show("Exporter la configuration", [
        el("p", {}, "Le fichier contient vos accès : gardez-le en lieu sûr. Le mot de passe sert à le chiffrer."),
        password.element, again.element,
    ], [
        button("text", "Annuler", () => dialog.close()),
        button("main", "Choisir où l'enregistrer", () => dialog.run(async () => {
            if (password.input.value !== again.input.value) {
                throw new Error("Les deux mots de passe sont différents.");
            }
            if (await call("export", { password: password.input.value })) {
                dialog.close();
                toast("Configuration exportée.");
            }
        })),
    ]);
}

async function resetConfig() {
    if (await confirmDialog("Repartir de zéro ?", ["Il faudra reconnecter vos clouds. Vos fichiers ne sont pas touchés."], "Repartir de zéro")) {
        await attempt(() => call("reset"));
        await connectionsChanged();
    }
}
