// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// The small pictures that are kept on the device, see thumbs.go.

let thumbsStatus = null;
let thumbsDialog = null;

function thumbsSummary() {
    if (!home.thumbs) {
        return "Désactivées : les photos de vos clouds sont téléchargées à chaque affichage.";
    }
    if (!thumbsStatus) {
        return "Gardées sur " + thisDevice() + " pour afficher vos photos plus vite.";
    }
    const { count, used, running, done, todo, waiting, failures } = thumbsStatus;
    const missing = plural(todo, "%d à préparer", "%d à préparer");
    return plural(count, "%d miniature", "%d miniatures") + " · " + formatSize(used)
        + (running ? " · préparation " + done.toLocaleString("fr") + " sur " + todo.toLocaleString("fr") + "…"
            : waiting === "wifi" ? " · " + missing + " dès que le téléphone sera en Wi-Fi"
            : waiting === "paused" ? " · en pause"
            : waiting === "full" ? " · place réservée presque pleine, les autres apparaissent quand vous les regardez"
            : failures.length ? " · incomplet" : "");
}

function thumbsChanged(status) {
    thumbsStatus = status;
    thumbsDialog?.();
    const summary = document.getElementById("thumbs-summary");
    summary && (summary.textContent = thumbsSummary());
}

const THUMB_LIMITS = [200, 500, 1000, 2000, 5000];

function showThumbs() {
    const dialog = new Dialog();
    const progress = el("div.body.progress", { role: "status" });
    const run = block => dialog.run(async () => {
        thumbsChanged(await block());
        home.thumbs = thumbsStatus.enabled;
        show();
    });
    const update = () => progress.replaceChildren(...[
        thumbsStatus?.running ? el("div.waiting", {}, el("span.spinner"), thumbsSummary()) : el("p", {}, thumbsSummary()),
        (thumbsStatus?.failures ?? []).map(({ message }) => el("p.error", {}, message)),
        home.thumbs && thumbsStatus && (thumbsStatus.running ? button("text", "Mettre en pause", () => attempt(() => call("thumbs.stop")), "close")
            : button("tonal", "Préparer maintenant", () => attempt(() => call("thumbs.run")), "sync")),
    ].flat().filter(Boolean));
    const show = () => {
        const limits = [...new Set([...THUMB_LIMITS, thumbsStatus?.limit ?? 500])].sort((a, b) => a - b);
        dialog.show("Miniatures", [
            progress,
            el("p", {}, "Les petites images de vos photos sont gardées sur " + thisDevice() + ". Elles s'affichent ainsi tout de suite, même si les photos sont chiffrées dans le cloud."),
            el("label.check", {}, el("input", { type: "checkbox", checked: home.thumbs,
                onchange: ({ target }) => run(() => call("thumbs.set", { off: !target.checked, limit: thumbsStatus?.limit ?? 0 })) }),
            el("span", {}, "Garder les miniatures", el("p.soft.small", {}, "Si vous décochez, elles sont effacées."))),
            home.thumbs && el("h2", {}, "Place maximale"),
            home.thumbs && el("div.choices", {}, limits.map(limit => el("label.check.choice", {},
                el("input", { type: "radio", name: "limit", checked: limit === thumbsStatus?.limit, onchange: () => run(() => call("thumbs.set", { off: false, limit })) }),
                el("span", {}, formatSize(limit * 1e6))))),
            el("p.soft", {}, "Quand c'est plein, les miniatures les moins regardées sont effacées. Vos photos ne sont jamais touchées."),
            el("p.soft", {}, "Elles sont chiffrées sur " + thisDevice() + "."
                + (onPhone() ? " Celles des photos qui sont encore sur le téléphone se font sans Internet. Les autres sont préparées en Wi-Fi seulement."
                    : " Elles sont préparées quand MesDrives est ouvert.")
                + " Pour préparer celle d'une photo qui n'est que dans le cloud, MesDrives doit télécharger la photo une fois."),
        ].flat().filter(Boolean), [
            home.thumbs && thumbsStatus?.count > 0 && button("text", "Tout effacer", () => run(async () => {
                const status = await call("thumbs.clear");
                thumbnails.clear();
                return status;
            })),
            button("main", "Fermer", () => dialog.close()),
        ].filter(Boolean));
        update();
    };
    thumbsDialog = update;
    dialog.onclose = () => {
        thumbsDialog = null;
        view.page === "settings" && !searching && renderSettings();
    };
    show();
    run(() => call("thumbs"));
}
