// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Links that let everybody open a file or a folder of a cloud.

"use strict";

const publicLinkEntry = items => items.length === 1 && !items[0].isPlace && !isLocal(items[0].id) && !isRoot(items[0].id)
    && ["Partager par un lien…", "link", () => sharePublicLink(items[0])];

async function copyText(input) {
    input.select();
    // The newer function may not be allowed inside of an app.
    if (!document.execCommand("copy")) {
        await navigator.clipboard.writeText(input.value);
    }
    toast("Lien copié.");
}

async function removePublicLink(link) {
    const name = nameOf(link.id);
    if (!await confirmDialog("Arrêter le partage ?", ["« " + name + " »", "Le lien ne fonctionnera plus. Le fichier reste dans votre cloud, et les personnes qui l'ont déjà téléchargé gardent leur copie."], "Arrêter le partage")) {
        return false;
    }
    const removed = await attempt(async () => {
        await call("link.remove", { id: link.id });
        return true;
    });
    removed && toast("« " + name + " » n'est plus partagé.");
    return !!removed;
}

async function sharePublicLink(item) {
    const dialog = new Dialog();
    const title = item.dir ? "Partager ce dossier" : "Partager ce fichier";
    const close = button("text", "Fermer", () => dialog.close());
    const showLink = link => {
        const address = field("Lien", { value: link.url, readOnly: true });
        address.input.addEventListener("focus", () => address.input.select());
        const copy = button(onPhone() ? "" : "main", "Copier", () => attempt(() => copyText(address.input)), "copy");
        dialog.show(title, [
            el("p", {}, el("b", {}, item.name)), address.element,
            el("p.soft", {}, "Toute personne qui a ce lien peut voir et télécharger " + (item.dir ? "tout le dossier, même ce que vous y ajouterez plus tard." : "ce fichier.") + " Elle ne peut rien modifier."),
            button("text", "Arrêter le partage", async () => await removePublicLink(link) && dialog.close(), "link"),
        ], [close, copy, onPhone() && button("main", "Envoyer", () => attempt(() => call("device.shareText", { text: link.url })), "share")].filter(Boolean));
    };
    dialog.show(title, [], [close]);
    await dialog.run(async () => {
        const link = await call("link", { id: item.id });
        if (link) {
            return showLink(link);
        }
        dialog.show(title, [
            el("p", {}, el("b", {}, item.name)),
            el("p", {}, "MesDrives va créer une adresse web. Toute personne qui la reçoit pourra voir et télécharger " + (item.dir ? "tout ce dossier" : "ce fichier") + ", sans compte et sans mot de passe."),
            el("p.soft", {}, "Vous pourrez arrêter le partage à tout moment : Paramètres, «\u00a0Fichiers et recherche\u00a0», puis «\u00a0Liens de partage\u00a0»."),
        ], [button("text", "Annuler", () => dialog.close()), button("main", "Créer le lien", () => dialog.run(async () => {
            const created = await call("link.create", { id: item.id, dir: !!item.dir });
            selection.size && clearSelection();
            showLink(created);
        }), "link")]);
    });
}

async function showPublicLinks() {
    const dialog = new Dialog();
    const show = links => dialog.show("Liens de partage", links.length ? [
        el("p.soft", {}, "Ces fichiers peuvent être ouverts par toute personne qui a leur lien. Les liens créés ailleurs, par exemple sur le site du cloud, ne sont pas dans cette liste."),
        ...links.map(link => el("div.secret", {}, icon(link.dir ? "folder" : "file"),
            el("span.grow", {}, nameOf(link.id), el("p.soft.small", {}, pathText(parentOf(link.id)))),
            button("text", "Voir", () => {
                dialog.close();
                sharePublicLink({ id: link.id, name: nameOf(link.id), dir: link.dir });
            }),
            iconButton("Arrêter le partage", "close", async () => await removePublicLink(link) && reload()))),
    ] : el("p", {}, "Vous n'avez créé aucun lien. Pour en créer un : " + (compact.matches ? "appuyez longuement sur un fichier, touchez les trois points" : "faites un clic droit sur un fichier")
        + ", puis choisissez « Partager par un lien… »."), [button("main", "Fermer", () => dialog.close())]);
    const reload = async () => show(await call("links"));
    dialog.show("Liens de partage", [], [button("text", "Fermer", () => dialog.close())]);
    await dialog.run(reload);
}
