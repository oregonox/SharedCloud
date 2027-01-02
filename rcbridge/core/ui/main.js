// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

const content = $("content");

const rowOf = event => event.target.closest?.(".row[data-index]");
const inDialog = () => !!document.querySelector("dialog[open]");

// Mouse.

// With fingers, tapping opens and pressing for longer selects.
const isTouch = event => event.pointerType ? event.pointerType !== "mouse" : touch.matches;
let press = null;

function startPress(event) {
    const row = rowOf(event);
    endPress();
    if (row && isTouch(event) && event.isPrimary) {
        const item = shown[row.dataset.index];
        press = {
            item,
            x: event.clientX,
            y: event.clientY,
            timer: setTimeout(() => {
                press = { done: true };
                pressed(item);
            }, 450),
        };
    }
}

// Two fingers never mean a file.
function ignorePress() {
    clearTimeout(press?.timer);
    press = { done: true };
}

function endPress() {
    clearTimeout(press?.timer);
    press = null;
}

function pressed(item) {
    if (item && !item.isPlace) {
        selection.has(item.id) ? selection.delete(item.id) : selection.add(item.id);
        updateSelection();
        android?.vibrate?.();
    }
}

content.addEventListener("pointerdown", startPress);
content.addEventListener("pointermove", event => {
    if (press?.item && Math.hypot(event.clientX - press.x, event.clientY - press.y) > 12) {
        endPress();
    }
});
content.addEventListener("pointercancel", endPress);
addEventListener("pointerup", () => {
    if (press?.timer) {
        // There is no click if the row was replaced in the meantime, like when
        // another cloud has answered.
        const { item } = press;
        endPress();
        press = { timer: setTimeout(() => {
            press = null;
            tapped(item);
        }, 80) };
    }
});
content.addEventListener("scroll", () => {
    wallScrolled();
    if (press?.timer) {
        endPress();
    }
    if (content.scrollTop + content.clientHeight > content.scrollHeight - 1500) {
        showMoreRows();
    }
});

function tapped(item) {
    if (selection.size) {
        pressed(item);
    } else if (isShowable(item) || isText(item)) {
        preview(item);
    } else if (isTrash()) {
        openItem(item);
    } else if (canShowPDF(item)) {
        // Names don't say anything about what is in the document.
        showPDF([item.id], item.name, item.snippet && searching?.query);
    } else {
        openItem(item);
    }
}

content.addEventListener("click", event => {
    const row = rowOf(event);
    const long = press?.done;
    endPress();
    if (row && isTouch(event)) {
        // The finger was lifted after selecting.
        long || tapped(shown[row.dataset.index]);
    } else if (row) {
        content.focus();
        select(Number(row.dataset.index), { toggle: event.ctrlKey, range: event.shiftKey });
    } else if (!event.target.closest("button, .card, .settings")) {
        clearSelectionIfAny();
    }
});

// Nobody wants to start another program for every photo.
const openOrShow = item => onPhotos() || isTrash() && (isShowable(item) || isText(item)) ? preview(item) : openItem(item);

function clearSelectionIfAny() {
    if (selection.size && view.page !== "settings") {
        clearSelection();
    }
}

content.addEventListener("dblclick", event => {
    const row = rowOf(event);
    if (row && !touch.matches && !event.ctrlKey && !event.shiftKey) {
        openOrShow(shown[row.dataset.index]);
    }
});

content.addEventListener("contextmenu", event => {
    if (view.page === "settings" && !searching) {
        return;
    }
    event.preventDefault();
    if (compact.matches && isTouch(event) || press) {
        // Pressing for longer selects instead.
        return;
    }
    const row = rowOf(event);
    if (!row) {
        clearSelectionIfAny();
        folderMenu(event.clientX, event.clientY);
        return;
    }
    const item = shown[row.dataset.index];
    if (!selection.has(item.id)) {
        select(Number(row.dataset.index));
    }
    itemMenu(item, event.clientX, event.clientY);
});

function folderMenu(x, y) {
    const dir = currentDir();
    openMenu(x, y, [
        dir && ["Nouveau dossier", "add", createFolder],
        dir && ["Ajouter des fichiers", "file", addFiles],
        dir && clipboard && ["Coller", "copy", paste, "Ctrl+V"],
        favoriteDirEntry(),
        offlineDirEntry(),
        dir && isLocal(dir) && !onPhone() && ["Afficher dans l'Explorateur", "open", () => attempt(() => call("show", { id: dir }))],
        ["Actualiser", "refresh", refresh, "F5"],
    ]);
}

function itemMenu(item, x, y) {
    const items = selectedItems();
    if (item.isPlace) {
        return openMenu(x, y, [["Ouvrir", "folder", () => openItem(item)]]);
    }
    if (isTrash()) {
        return openMenu(x, y, [["Restaurer", "undo", () => restoreTrash(items)], ["Supprimer définitivement", "delete", () => emptyTrash(items), "warn"]]);
    }
    const single = items.length === 1;
    openMenu(x, y, [
        single && ["Ouvrir", "open", () => openItem(item), "Entrée"],
        single && (isShowable(item) || isText(item)) && [isVideo(item) ? "Lire ici" : "Aperçu", "eye", () => preview(item), "Espace"],
        single && !item.dir && ["Ouvrir avec…", "open", () => openItem(item, { choose: true })],
        single && (searching || ["favorites", "offline", "photos", "large", "doubles"].includes(view.page)) && ["Ouvrir le dossier qui le contient", "folder", () => go({ page: "dir", id: item.parent })],
        single && isLocal(item.id) && !onPhone() && ["Afficher dans l'Explorateur", "open", () => attempt(() => call("show", { id: item.id }))],
        single && "-",
        ["Couper", "cut", () => copySelection(true), "Ctrl+X"],
        ["Copier", "copy", () => copySelection(false), "Ctrl+C"],
        items.some(i => !isLocal(i.id)) && [onPhone() ? "Télécharger" : "Télécharger sur le PC", "download", downloadSelection],
        "-",
        albumEntry(items),
        albumRemoveEntry(items),
        favoriteEntry(items),
        offlineEntry(items),
        publicLinkEntry(items),
        single && ["Renommer", "edit", renameSelection, "F2"],
        ["Supprimer", "delete", deleteSelection, "warn"],
    ]);
}

// Back and forward buttons of the mouse.
addEventListener("mouseup", event => {
    if (event.button === 3 && !inDialog()) {
        event.preventDefault();
        goBack();
    }
});

// Keyboard.

addEventListener("keydown", event => {
    if (inDialog()) {
        return;
    }
    const typing = event.target.matches?.("input, select");
    const key = event.key.toLowerCase();

    if (event.ctrlKey && key === "f") {
        event.preventDefault();
        $("query").focus();
        $("query").select();
    } else if (event.key === "F5" || event.ctrlKey && key === "r") {
        event.preventDefault();
        refresh();
    } else if (event.altKey && event.key === "ArrowLeft") {
        event.preventDefault();
        goBack();
    } else if (event.altKey && event.key === "ArrowUp") {
        event.preventDefault();
        goUp();
    } else if (event.key === "Escape") {
        if (selection.size) {
            clearSelection();
        } else if (searching) {
            stopSearch();
        } else if (clipboard) {
            clipboard = null;
            render();
        }
    } else if (typing) {
        if (event.key === "ArrowDown" && event.target === $("query") && shown.length) {
            event.preventDefault();
            content.focus();
            select(0);
        }
    } else if (view.page === "settings" && !searching) {
        return;
    } else if (event.ctrlKey && key === "a") {
        event.preventDefault();
        selectAll();
    } else if (event.ctrlKey && (key === "c" || key === "x")) {
        copySelection(key === "x");
    } else if (event.ctrlKey && key === "v") {
        paste();
    } else if (event.target.closest?.("button")) {
        // Let the button handle everything else.
        return;
    } else if (event.key === "Backspace") {
        goUp();
    } else if (event.key === "Delete") {
        deleteSelection();
    } else if (event.key === "F2") {
        renameSelection();
    } else if (event.key === "Enter" || event.key === " ") {
        event.preventDefault();
        const items = shown.filter(item => selection.has(item.id));
        if (items.length === 1) {
            const quick = event.key === " " && (isShowable(items[0]) || isText(items[0]));
            quick ? preview(items[0]) : event.key === "Enter" && openOrShow(items[0]);
        }
    } else if (["ArrowDown", "ArrowUp", "Home", "End", "PageDown", "PageUp"].includes(event.key)
        || isGrid() && ["ArrowLeft", "ArrowRight"].includes(event.key)) {
        event.preventDefault();
        moveFocus(event);
    } else if (event.key.length === 1 && !event.ctrlKey && !event.altKey && !event.metaKey) {
        // Typing selects the next file that starts with it.
        jumpTo(event.key);
    }
});

let cursor = -1;

function moveFocus(event) {
    if (!shown.length || onYears()) {
        return;
    }
    const start = event.shiftKey && cursor >= 0 ? cursor : shown.findIndex(item => item.id === anchor);
    const columns = isGrid() && !onPhotos() ? getComputedStyle(content.querySelector(".table")).gridTemplateColumns.split(" ").length : 1;
    const page = isGrid() ? 3 * columns : 12;
    const step = { ArrowDown: columns, ArrowUp: -columns, ArrowLeft: -1, ArrowRight: 1, PageDown: page, PageUp: -page, Home: -shown.length, End: shown.length }[event.key];
    cursor = Math.max(0, Math.min(shown.length - 1, start < 0 ? (step > 0 ? 0 : shown.length - 1) : start + step));
    if (onPhotos()) {
        cursor = nextTile(start, event.key);
    }
    showRow(cursor);
    select(cursor, { range: event.shiftKey });
}

let typed = "";
let typedTimer = 0;

function jumpTo(letter) {
    clearTimeout(typedTimer);
    typedTimer = setTimeout(() => typed = "", 900);
    typed += letter;
    const fold = text => text.normalize("NFD").replace(/\p{Mn}/gu, "").toLowerCase();
    const index = shown.findIndex(item => fold(item.name).startsWith(fold(typed)));
    if (index >= 0) {
        showRow(index);
        select(index);
    }
}

// Drag and drop inside of the app. Like in the Windows Explorer, this moves
// files within a place and copies them to other places.

let dragged = null;

content.addEventListener("dragstart", event => {
    const row = rowOf(event);
    if (!row) {
        return event.preventDefault();
    }
    if (!selection.has(shown[row.dataset.index].id)) {
        select(Number(row.dataset.index));
    }
    dragged = selectedItems().map(item => item.id);
    if (!dragged.length) {
        dragged = null;
        return event.preventDefault();
    }
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("text/plain", "");
});

function samePlace(sources, target) {
    const key = id => isLocal(id) ? id.slice(0, 3).toLowerCase() : id.split(":")[0];
    return sources.every(source => key(source) === key(target));
}

function dropTarget(event) {
    const element = event.target.closest?.("[data-drop]");
    const id = element?.dataset.drop || (event.target.closest?.("#content") ? currentDir() : null);
    return id ? { id, element: element?.dataset.drop ? element : content } : null;
}

function dropMove(event, id) {
    return event.ctrlKey ? false : event.shiftKey ? true : samePlace(dragged, id);
}

let over = null;

function setOver(element) {
    if (over !== element) {
        over?.classList.remove("over", "drop-here");
        over = element;
        over?.classList.add(over === content ? "drop-here" : "over");
    }
}

const isFileDrag = event => event.dataTransfer?.types.includes("Files");

addEventListener("dragover", event => {
    if (!dragged && !isFileDrag(event)) {
        return;
    }
    event.preventDefault();
    const target = dropTarget(event);
    const useless = dragged && target && dragged.some(id => id === target.id || inside(target.id, id)
        || (parentOf(id) === target.id && !event.ctrlKey));
    if (!target || useless || inDialog()) {
        event.dataTransfer.dropEffect = "none";
        setOver(null);
        $("drag-hint").hidden = true;
        return;
    }
    const move = dragged ? dropMove(event, target.id) : false;
    event.dataTransfer.dropEffect = move ? "move" : "copy";
    setOver(target.element);
    const place = placeOf(target.id);
    const name = place?.id === target.id ? place.name : target.id.split(/[/:]/).filter(Boolean).at(-1);
    const hint = $("drag-hint");
    hint.textContent = (move ? "Déplacer vers « " : "Copier vers « ") + name + " »";
    hint.style.left = Math.min(event.clientX + 16, innerWidth - 220) + "px";
    hint.style.top = Math.min(event.clientY + 18, innerHeight - 40) + "px";
    hint.hidden = false;
});

function endDrag() {
    dragged = null;
    setOver(null);
    $("drag-hint").hidden = true;
}

addEventListener("dragleave", event => {
    if (!event.relatedTarget) {
        setOver(null);
        $("drag-hint").hidden = true;
    }
});
addEventListener("dragend", endDrag);

let fileDropTarget = null;

addEventListener("drop", event => {
    event.preventDefault();
    const target = $("drag-hint").hidden || inDialog() ? null : dropTarget(event);
    if (dragged && target) {
        const sources = dragged;
        const move = dropMove(event, target.id);
        clearSelection();
        transfer(sources, target.id, move);
    } else if (isFileDrag(event)) {
        // The window tells the paths a bit later.
        fileDropTarget = target?.id ?? null;
        if (!target) {
            toast("Ouvrez d'abord un dossier, puis déposez-y vos fichiers.");
        }
    }
    endDrag();
}, true);

// Files from the Windows Explorer.
async function filesDropped(paths) {
    const target = fileDropTarget;
    fileDropTarget = null;
    if (target) {
        const sources = await attempt(() => call("dropped", { paths }));
        sources?.length && transfer(sources, target, false);
    }
}

// Start.

$("clear").append(icon("close"));
$("search").prepend(icon("search"));
$("back").addEventListener("click", () => selection.size && compact.matches ? clearSelection() : goBack());
$("clear").addEventListener("click", () => stopSearch());
$("query").addEventListener("input", queryChanged);

listen({
    progress: data => {
        progress = data;
        renderBottom();
    },
    transferred,
    common: commonChanged,
    contents: contentsChanged,
    backup: backupChanged,
    offline: offlineChanged,
    thumbs: thumbsChanged,
    google: googleChanged,
    shared: devicesChanged,
    search: () => onPhotos() ? findPhotos() : findFiles(),
    auth: authEvent,
    scanning: data => scan?.progress(data),
    saved: ({ name, dir, conflict, error }) => {
        if (error) {
            toast("« " + name + " » n'a pas pu être enregistré dans le cloud : " + error + " MesDrives réessaie toutes les minutes.", 12000);
            return;
        }
        toast(conflict
            ? "Le fichier avait aussi changé dans le cloud. Votre version est enregistrée sous le nom « " + name + " »."
            : "« " + name + " » est enregistré dans le cloud.", conflict ? 12000 : 5000);
        if (!searching && dir === currentDir()) {
            load();
        }
    },
});
// Files may have been changed by other apps in the meantime.
async function appResumed() {
    await attempt(refreshHome);
    call("resumed").catch(() => {});
    if (!inDialog() && !menu && !searching) {
        load();
    }
}

// Another part of the app wants to show something.
async function appShow(target) {
    await attempt(refreshHome);
    go(target);
}

window.runtime?.OnFileDrop?.((x, y, paths) => filesDropped(paths), false);

attempt(async () => {
    home = await call("home");
    go(startPage(), false);
    continueScan();
});
