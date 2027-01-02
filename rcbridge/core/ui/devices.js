// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// Albums and favorites that are the same on all devices.

"use strict";

// Another device has changed something.
async function devicesChanged() {
    await attempt(refreshHome);
    await loadAlbums();
    if (!searching && !selection.size && !inDialog()) {
        view.page === "favorites" ? load() : render();
    }
}

async function showDevices() {
    const dialog = new Dialog();
    const show = status => dialog.show("Albums et favoris", [
        el("p", {}, "Vos albums et vos favoris sont les mêmes sur tous vos appareils. MesDrives les garde dans votre dossier commun « "
            + status.folder + " », chiffrés comme vos fichiers. Chaque appareil qui utilise ce dossier les retrouve."),
        el("p.soft", {}, "Les favoris qui sont " + (onPhone() ? "sur le téléphone" : "sur le PC") + " restent sur cet appareil."),
        el("p", { role: "status" }, status.success ? "Dernière mise à jour : " + timeFormat.format(status.success) + "." : "Pas encore envoyés dans vos clouds."),
        status.error && el("p.error", {}, status.error),
    ], [button("text", "Fermer", () => dialog.close()),
        button("main", "Mettre à jour", () => dialog.run(async () => show(await call("shared.run"))), "sync")]);
    dialog.show("Albums et favoris", [], [button("text", "Fermer", () => dialog.close())]);
    await dialog.run(async () => show(await call("shared")));
}
