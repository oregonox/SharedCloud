// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

// The page with all photos: they fill the whole window with different sizes, and
// the dates are on top of them. The place of every photo is calculated, and only
// the visible ones exist. This is what makes it fast with thousands of them.

"use strict";

const WALL_GAP = 2;
// The height of the bar at the top, which is above the photos.
const WALL_TOP = 64;

// Where photos go on small screens, as [column, row, width, height]. Every group
// fills whole rows: the first shape takes what is left over by the other ones.
const PAIR = half => [[0, 0, half, half], [half, 0, half, half]];
const SHAPES = {
    large: {
        columns: 6,
        alone: [[0, 0, 6, 4]],
        first: [
            [[0, 0, 4, 4], [4, 0, 2, 2], [4, 2, 2, 2]],
            [[0, 0, 6, 5]],
            PAIR(3),
        ],
        next: [
            [[0, 0, 2, 2], [2, 0, 2, 2], [4, 0, 2, 2]],
            [[0, 0, 2, 2], [2, 0, 4, 4], [0, 2, 2, 2]],
            [[0, 0, 2, 2], [2, 0, 2, 2], [4, 0, 2, 2]],
            [[0, 0, 4, 4], [4, 0, 2, 2], [4, 2, 2, 2]],
        ],
    },
    small: {
        columns: 4,
        alone: [[0, 0, 4, 2]],
        first: [
            [[0, 0, 2, 2], [2, 0, 2, 1], [2, 1, 1, 1], [3, 1, 1, 1]],
            [[0, 0, 2, 2], [2, 0, 1, 1], [3, 0, 1, 1], [2, 1, 1, 1], [3, 1, 1, 1]],
            PAIR(2),
            [[0, 0, 2, 2], [2, 0, 2, 1], [2, 1, 2, 1]],
        ],
        next: [[[0, 0, 1, 1], [1, 0, 1, 1], [2, 0, 1, 1], [3, 0, 1, 1]]],
    },
};

// Large windows have continuous rows with photos of different widths.
const WIDTHS = { large: [1.6, 1, .8, 1.3, .9, 1.4, 1], small: [1.4, 1, 1, 1.2, 1, 1, 1] };

// Returns the place of every photo, and the rows, which are for finding them
// quickly. The counts are the sizes of the groups.
function arrangeWall(counts, width, size) {
    const tiles = [];
    const rows = [];
    let top = 0;
    const add = (places, height) => {
        rows.push({ top, start: tiles.length });
        // The edges are rounded, and not the sizes. Otherwise, gaps would differ.
        places.forEach(([left, upper, right, lower]) => tiles.push({
            x: left, y: top + upper, width: right - left - WALL_GAP, height: lower - upper - WALL_GAP,
        }));
        top += height;
    };

    if (width < 640) {
        const { columns, alone, first, next } = SHAPES[size];
        const edge = position => Math.round(position * (width + WALL_GAP) / columns);
        const addShape = shape => add(shape.map(([x, y, w, h]) => [edge(x), edge(y), edge(x + w), edge(y + h)]),
            edge(Math.max(...shape.map(([, y, , h]) => y + h))));
        for (let i = 0; i < counts.length; i++) {
            if (counts[i] === 1) {
                // Two days with one photo share a row.
                const isPair = counts[i + 1] === 1;
                addShape(isPair ? PAIR(columns / 2) : alone);
                i += isPair;
                continue;
            }
            const shape = first[counts[i] % next[0].length];
            addShape(shape);
            for (let n = shape.length, j = 0; n < counts[i]; n += next[0].length, j++) {
                addShape(next[j % next.length]);
            }
        }
        return { tiles, rows, height: top };
    }

    const total = counts.reduce((sum, count) => sum + count, 0);
    const perRow = Math.max(3, Math.round(width / (size === "large" ? 270 : 150)));
    const height = Math.round(width / perRow * (size === "large" ? .85 : 1));
    const widths = WIDTHS[size];
    for (let start = 0, row = 0; start < total; start += perRow, row++) {
        const weights = Array.from({ length: perRow }, (_, i) => widths[(row * 3 + i) % widths.length]);
        const sum = weights.reduce((a, b) => a + b);
        let before = 0;
        const edges = [0, ...weights.map(weight => Math.round((before += weight) / sum * (width + WALL_GAP)))];
        add(edges.slice(0, Math.min(perRow, total - start)).map((left, i) => [left, 0, edges[i + 1], height]), height);
    }
    return { tiles, rows, height: top };
}

// The last one for which the condition is true. It must be true for all before.
function lastIndex(list, isTrue) {
    let [low, high] = [0, list.length];
    while (low < high) {
        const middle = low + high >> 1;
        isTrue(list[middle]) ? low = middle + 1 : high = middle;
    }
    return low - 1;
}

// What is shown now: { element, tiles, rows, height, width, groups, cells }.
let wall = null;
const onYears = () => onPhotos() && !onFolders() && photoView().period === "year";

// Groups have a period, a folder or both. The smallest one is what can be
// selected.
function wallGroups() {
    let period = null;
    return [...arrangedPhotos().headings].map(([start, headings]) => {
        const folder = headings.find(heading => heading.isFolder);
        const own = headings.find(heading => !heading.isFolder);
        period = own ?? period;
        return { start, period, isNew: !!own, folder, heading: folder ?? own };
    });
}

function photoWall() {
    const { period } = photoView();
    const width = $("content").clientWidth;
    const groups = wallGroups();
    const starts = groups.length ? groups.map(group => group.start) : [0];
    const counts = starts.map((start, i) => (starts[i + 1] ?? shown.length) - start);
    const element = el("div.photos.wall-photos", { role: "grid" });
    wall = { element, width, groups, cells: new Map(), ...arrangeWall(counts, width, ["day", "week"].includes(period) ? "large" : "small") };
    element.style.height = wall.height + "px";
    return element;
}

const wallScroll = () => $("content").scrollTop - wall.element.offsetTop;

// Large tiles need a better picture. There is only one size for videos.
const wallPicture = (item, { width, height }) =>
    !isVideo(item) && Math.max(width, height) * Math.min(devicePixelRatio, 2) > 600 ? "/cover" : "/photo";

function wallCell(index, isBare) {
    const item = shown[index];
    const tile = wall.tiles[index];
    const cell = cellFor(item, index, isBare ? "" : wallPicture(item, tile));
    cell.isBare = isBare;
    placeTile(cell, tile);
    return cell;
}

function placeTile({ style }, { x, y, width, height }) {
    style.transform = "translate(" + x + "px, " + y + "px)";
    style.width = width + "px";
    if (height) {
        style.height = height + "px";
    }
}

// Don't load what was only passed while scrolling.
function removeCell(cell) {
    const image = cell.querySelector(".picture > img");
    if (image && !image.naturalWidth && !image.failed) {
        thumbnails.delete(image.key);
        image.removeAttribute("src");
    }
    cell.heading?.remove();
    cell.remove();
}

// Create what is visible and remove everything else. Without pictures, this can
// follow any movement.
function paintWall(isBare = false) {
    if (!wall) {
        return;
    }
    const { rows, tiles, cells, element, groups } = wall;
    const top = wallScroll();
    const first = rows[Math.max(0, lastIndex(rows, row => row.top < top - 500))].start;
    const end = rows[lastIndex(rows, row => row.top < top + $("content").clientHeight + 800) + 1]?.start ?? tiles.length;

    for (const [index, cell] of cells) {
        if (index < first || index >= end) {
            removeCell(cell);
            cells.delete(index);
        }
    }
    const old = Math.min(...cells.keys());
    const next = cells.get(old) ?? null;
    let group = lastIndex(groups, ({ start }) => start < first) + 1;
    for (let index = first; index < end; index++) {
        const isStart = groups[group]?.start === index;
        const cell = cells.get(index);
        if (!cell) {
            const added = wallCell(index, isBare);
            added.heading = isStart ? wallHeading(groups[group]) : null;
            added.classList.toggle("dated", isStart);
            added.heading && element.insertBefore(added.heading, index < old ? next : null);
            element.insertBefore(added, index < old ? next : null);
            cells.set(index, added);
        } else if (cell.isBare && !isBare) {
            const filled = wallCell(index, false);
            filled.heading = cell.heading;
            filled.classList.toggle("dated", isStart);
            cell.replaceWith(filled);
            cells.set(index, filled);
        }
        group += isStart;
    }
    updateWallTop();
}

// Dates.

const wallDayFormat = new Intl.DateTimeFormat("fr", { weekday: "long", day: "numeric", month: "long" });
const shortDayFormat = new Intl.DateTimeFormat("fr", { weekday: "short", day: "numeric", month: "short" });
const dayOnlyFormat = new Intl.DateTimeFormat("fr", { day: "numeric", month: "long" });

const isNearDay = text => ["Aujourd'hui", "Hier"].includes(text);

// The year of days is somewhere else. Long names would not fit.
function shortTitle({ text, time }, maxLength) {
    const { period } = photoView();
    if (text.length <= maxLength && period !== "day" || !time || isNearDay(text)) {
        return text;
    }
    if (period !== "day") {
        const short = capitalized(scrubMonthFormat.format(time));
        return period !== "month" ? text : short.length <= maxLength ? short : capitalized(scrubShortFormat.format(time));
    }
    const long = capitalized(wallDayFormat.format(time));
    return long.length <= maxLength ? long : capitalized(shortDayFormat.format(time));
}

function groupTitle({ period, folder }, maxLength) {
    return period ? shortTitle(period, maxLength) : folder.text;
}

function groupDetails({ period, folder, heading }, isShort) {
    const day = photoView().period === "day" && period?.time;
    const year = day && String(new Date(period.time).getFullYear());
    const isNear = day && isNearDay(period.text);
    return [isNear && !isShort && dayOnlyFormat.format(period.time), day && !(isShort && (isNear || year === String(new Date().getFullYear()))) && year,
        period && folder?.text, countPhotos(headingItems(heading))].filter(Boolean)
        .join(" · ").replace(/^(\d+ \S+) · (\d{4})/, "$1 $2");
}

// The date above the first photo of a group.
function wallHeading(group) {
    const { x, y, width } = wall.tiles[group.start];
    const select = iconButton("Sélectionner ce groupe", "check", () => {
        const items = headingItems(group.heading);
        const all = items.every(item => selection.has(item.id));
        items.forEach(item => all ? selection.delete(item.id) : selection.add(item.id));
        updateSelection();
    });
    select.prepend(icon("check-off"));
    // The button is only there while selecting on small screens.
    const title = group.isNew ? groupTitle(group, (width - (compact.matches ? 22 : 66)) / 9.5) : group.folder.text;
    const isShortened = photoView().period === "month" && group.period && title === capitalized(scrubShortFormat.format(group.period.time));
    const details = (isShortened ? new Date(group.period.time).getFullYear() + " · " : "")
        + (group.isNew ? groupDetails(group, true) : countPhotos(headingItems(group.heading)));
    const element = el("h2.month", { title: title + ", " + details }, el("span.texts", {}, el("b", {}, title), el("span", {}, details)), select);
    element.heading = group.heading;
    element.top = y;
    placeTile(element, { x, y, width });
    updateHeading(element);
    return element;
}

const isGroupSelected = heading => selection.size > 0 && headingItems(heading).every(item => selection.has(item.id));
const updateHeading = element => element.querySelector("button").setAttribute("aria-pressed", String(isGroupSelected(element.heading)));

function updatePhotoHeadings() {
    if (onPhotos()) {
        $("content").querySelectorAll(".photos .month").forEach(updateHeading);
        updateWallTop();
    }
}

// The bar at the top says which photos are visible.

const firstVisible = () => wall.rows[Math.max(0, lastIndex(wall.rows, row => row.top <= wallScroll() + WALL_TOP / 2))].start;

// Without photos behind it, the bar looks like on other pages.
function wallTitle() {
    if (onFolders()) {
        const folders = otherFolders();
        return ["Photos", folders.length ? plural(folders.length, "%d dossier", "%d dossiers")
            + (folders.every(({ id }) => isLocal(id)) ? " sur " + thisDevice() : "") : ""];
    }
    const name = openedFolder() ? openedFolderName() : "Photos";
    if (onYears() && shown.length) {
        // Something else may be above the years.
        return $("content").scrollTop < $("content").querySelector(".years").offsetTop - WALL_TOP / 2 ? [name, countPhotos(shown)] : ["", ""];
    }
    const group = wall && wallScroll() > -WALL_TOP / 2 && wall.groups[lastIndex(wall.groups, ({ start }) => start <= firstVisible())];
    return group ? [groupTitle(group, 16), groupDetails(group)]
        : [name, shown.length ? countPhotos(shown) : ""];
}

function updateWallTop() {
    if (!onPhotos()) {
        return;
    }
    const isPlain = !shown.length || $("content").scrollTop < 8 && $("content").firstChild !== (wall?.element ?? $("content").querySelector(".years"));
    document.body.classList.toggle("plain", isPlain);
    if (wall) {
        const scroll = wallScroll();
        for (const { heading } of wall.cells.values()) {
            // The bar already has this date. While selecting, the first group needs
            // its button, so it is moved below the bar.
            const isFirst = heading?.top === 0 && scroll >= 0;
            heading?.classList.toggle("first", isFirst);
            heading?.classList.toggle("under", !isFirst && heading.top - scroll < WALL_TOP - 8);
        }
    }
    updateScrubber();
    if (compact.matches && selection.size) {
        return;
    }
    const [title, details] = wallTitle();
    const old = $("crumbs").firstChild;
    if (old?.className !== "wall-title" || old.firstChild.textContent !== title || old.lastChild.textContent !== details) {
        $("crumbs").replaceChildren(el("span.wall-title", { title }, el("b", {}, title), el("span", {}, details)));
    }
}

// Moving around.

function scrollWall(top) {
    $("content").scrollTop = top + wall.element.offsetTop;
    paintWall();
}

// Scroll only as far as needed, and not below one of the bars.
function showTile(index) {
    const tile = wall?.tiles[index];
    if (!tile) {
        return;
    }
    const scroll = wallScroll();
    const space = $("content").clientHeight - (compact.matches ? 80 : 0);
    if (tile.y < scroll + WALL_TOP) {
        scrollWall(tile.y - WALL_TOP);
    } else if (tile.y + tile.height > scroll + space) {
        scrollWall(Math.min(tile.y - WALL_TOP, tile.y + tile.height - space));
    }
}

// What the arrow keys lead to.
function nextTile(index, key) {
    const last = wall.tiles.length - 1;
    const steps = { ArrowLeft: -1, ArrowRight: 1, Home: -last, End: last };
    if (index < 0 || steps[key]) {
        return Math.max(0, Math.min(last, index < 0 ? key === "End" ? last : 0 : index + steps[key]));
    }
    const direction = key.endsWith("Down") ? 1 : -1;
    for (let i = key.startsWith("Page") ? 3 : 1; i > 0; i--) {
        const from = wall.tiles[index];
        const center = from.x + from.width / 2;
        let best = null;
        for (let other = index + direction; wall.tiles[other] && Math.abs(other - index) < 50; other += direction) {
            const tile = wall.tiles[other];
            const distance = direction > 0 ? tile.y - from.y - from.height : from.y - tile.y - tile.height;
            if (distance >= 0) {
                const score = distance + Math.max(0, tile.x - center, center - tile.x - tile.width);
                best = !best || score < best.score ? { score, other } : best;
            }
        }
        index = best?.other ?? index;
    }
    return index;
}

// Go to the start of a group. In continuous rows, its date must be visible, so
// it is below the bar.
function showStart(index) {
    index >= 0 && wall && scrollWall(wall.tiles[index].y - (wall.width < 640 ? 0 : WALL_TOP));
}

// Show the same photos in another way.
function setPeriod(period) {
    const item = wall && $("content").scrollTop > 0 ? shown[firstVisible()] : null;
    setPhotoView({ period });
    item && wall && scrollWall(wall.tiles[shown.indexOf(item)].y);
}

// Two fingers change the period: years, months, days. The photo between them stays
// there. On a PC, this is a touchpad, or the wheel together with Ctrl.

const PINCH_OUT = 1.3;
const PINCH_IN = .77;
let pinch = null;

// Weeks are between months and days, but they are only used by who chose them.
const finerPeriod = period => ({ year: "month", month: "day", none: "day", week: "day" })[period];
const coarserPeriod = period => ({ day: "month", week: "month", month: "year", none: "year" })[period];

const pinchElement = () => wall?.element ?? $("content").querySelector(".years");

// The photo that is the closest one to this point of the window.
function photoAt(x, y) {
    const { left, top } = wall.element.getBoundingClientRect();
    const [px, py] = [x - left, y - top];
    const row = Math.max(0, lastIndex(wall.rows, other => other.top <= py));
    const end = wall.rows[row + 1]?.start ?? wall.tiles.length;
    let best = null;
    for (let index = wall.rows[row].start; index < end; index++) {
        const tile = wall.tiles[index];
        const distance = Math.hypot(Math.max(0, tile.x - px, px - tile.x - tile.width), Math.max(0, tile.y - py, py - tile.y - tile.height));
        best = !best || distance < best.distance ? { distance, index } : best;
    }
    return shown[best.index];
}

// Returns whether there is another period.
function zoomPeriod(isFiner, x, y) {
    const { period } = photoView();
    const next = (isFiner ? finerPeriod : coarserPeriod)(period);
    const content = $("content");
    if (!next || !pinchElement()) {
        return false;
    }
    let item = null;
    if (wall) {
        item = photoAt(x, y);
    } else {
        const years = [...content.querySelectorAll(".year")];
        const distance = year => {
            const { top, bottom, left, right } = year.getBoundingClientRect();
            return Math.hypot(Math.max(0, top - y, y - bottom), Math.max(0, left - x, x - right));
        };
        item = years.sort((a, b) => distance(a) - distance(b))[0].firstPhoto;
    }
    setPhotoView({ period: next });
    if (wall) {
        const tile = wall.tiles[shown.indexOf(item)];
        // The start of a year belongs to the top, and not below the fingers.
        period === "year" ? showStart(shown.indexOf(item))
            : tile && scrollWall(tile.y + tile.height / 2 - (y - content.getBoundingClientRect().top));
    } else {
        const starts = [...content.querySelectorAll(".year")];
        const year = starts.findLast(({ firstPhoto }) => shown.indexOf(firstPhoto) <= shown.indexOf(item));
        if (year) {
            const { top, height } = year.getBoundingClientRect();
            content.scrollTop += top + height / 2 - y;
        }
    }
    const element = pinchElement();
    setPinchOrigin(element, x, y);
    element?.animate([{ transform: "scale(" + (isFiner ? .8 : 1.2) + ")", opacity: .3 }, { transform: "none", opacity: 1 }],
        { duration: 220, easing: "cubic-bezier(.2, .7, .3, 1)" });
    android?.vibrate?.();
    return true;
}

function setPinchOrigin(element, x, y) {
    const { left, top } = element.getBoundingClientRect();
    element.style.transformOrigin = x - left + "px " + (y - top) + "px";
}

const pinchDistance = ([a, b]) => Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);

function startPinch(event) {
    if (event.touches.length !== 2 || !onPhotos() || searching || !pinchElement()) {
        return endPinch();
    }
    event.cancelable && event.preventDefault();
    ignorePress();
    const [a, b] = event.touches;
    pinch = { distance: pinchDistance(event.touches), x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2, element: pinchElement() };
    setPinchOrigin(pinch.element, pinch.x, pinch.y);
}

function movePinch(event) {
    if (!pinch || event.touches.length !== 2) {
        return;
    }
    event.cancelable && event.preventDefault();
    const { period } = photoView();
    const scale = pinchDistance(event.touches) / Math.max(1, pinch.distance);
    const isPossible = !!(scale > 1 ? finerPeriod : coarserPeriod)(period);
    if (isPossible && (scale > PINCH_OUT || scale < PINCH_IN)) {
        pinch.element.style.transform = "";
        zoomPeriod(scale > 1, pinch.x, pinch.y);
        // The next period needs another movement of the same size.
        pinch.element = pinchElement();
        pinch.distance = pinchDistance(event.touches);
        return;
    }
    // There is some resistance at both ends.
    const shownScale = isPossible ? scale : 1 + Math.max(-.06, Math.min(.06, (scale - 1) / 6));
    pinch.element.style.transform = "scale(" + shownScale + ")";
}

function endPinch() {
    if (!pinch) {
        return;
    }
    const { element } = pinch;
    pinch = null;
    const { transform } = element.style;
    element.style.transform = "";
    transform && element.animate([{ transform }, { transform: "none" }], { duration: 160, easing: "ease-out" });
}

$("content").addEventListener("touchstart", startPinch, { passive: false });
$("content").addEventListener("touchmove", movePinch, { passive: false });
$("content").addEventListener("touchend", endPinch);
$("content").addEventListener("touchcancel", endPinch);

let wheelZoom = { amount: 0, time: 0 };
$("content").addEventListener("wheel", event => {
    if (!event.ctrlKey || !onPhotos()) {
        return;
    }
    event.preventDefault();
    const now = event.timeStamp;
    // Only the last movement counts, and one step is enough for a while.
    if (now < wheelZoom.pause) {
        return;
    }
    wheelZoom.amount = (now - wheelZoom.time < 300 ? wheelZoom.amount : 0) + event.deltaY;
    wheelZoom.time = now;
    if (Math.abs(wheelZoom.amount) >= 30) {
        zoomPeriod(wheelZoom.amount < 0, event.clientX, event.clientY);
        wheelZoom = { amount: 0, time: now, pause: now + 350 };
    }
}, { passive: false });

// The handle at the right side goes to any date quickly. Large windows show the
// dates next to it.

const scrubber = el("div", { id: "scrubber", "aria-hidden": "true", hidden: true },
    el("div.marks"), el("div.handle", {}, el("span.bubble"), el("span.grip")));
document.body.append(scrubber);
let scrub = null;
let scrubTimer = 0;

const maxScroll = () => $("content").scrollHeight - $("content").clientHeight;
const scrubMonthFormat = new Intl.DateTimeFormat("fr", { month: "short", year: "numeric" });
const scrubShortFormat = new Intl.DateTimeFormat("fr", { month: "short" });

function updateScrubber() {
    const max = maxScroll();
    scrubber.hidden = !wall || max < (compact.matches ? 2 * $("content").clientHeight : 1);
    if (scrubber.hidden) {
        return;
    }
    const space = $("content").getBoundingClientRect();
    const key = [space.top, space.right, space.height, max, compact.matches].join();
    if (wall.scrubKey !== key) {
        wall.scrubKey = key;
        wall.track = space.height - WALL_TOP - (compact.matches ? 140 : 36);
        scrubber.style.top = space.top + WALL_TOP + "px";
        scrubber.style.left = space.right + "px";
        scrubber.style.height = wall.track + "px";
        scrubber.firstChild.replaceChildren(...compact.matches ? [] : scrubMarks());
    }
    scrubber.lastChild.style.transform = "translateY(" + Math.min(1, $("content").scrollTop / max) * wall.track + "px)";
    if (scrub) {
        const time = photoTime(shown[firstVisible()]);
        scrubber.querySelector(".bubble").textContent = time > 0 ? scrubMonthFormat.format(time) : "Date inconnue";
    }
}

// Years are more important than months if there isn't enough space.
function scrubMarks() {
    const places = new Map();
    const known = new Set();
    const years = new Set();
    shown.forEach((item, index) => {
        const time = photoTime(item);
        const date = time > 0 ? new Date(time) : null;
        const month = date && date.getFullYear() * 12 + date.getMonth();
        if (date && !known.has(month)) {
            const top = Math.min(1, (wall.tiles[index].y + wall.element.offsetTop) / maxScroll()) * wall.track;
            const isYear = !years.has(date.getFullYear());
            places.set(top, { top, isYear, text: isYear ? String(date.getFullYear()) : scrubShortFormat.format(date) });
            known.add(month);
            years.add(date.getFullYear());
        }
    });
    const used = [];
    return [...places.values()].sort((a, b) => b.isYear - a.isYear || a.top - b.top).filter(({ top }) =>
        used.every(other => Math.abs(other - top) >= 20) && used.push(top)).map(({ top, isYear, text }) => {
        const mark = el("span" + (isYear ? ".big" : ""), {}, text);
        mark.style.top = top + "px";
        return mark;
    });
}

function wallScrolled() {
    if (!onPhotos()) {
        return;
    }
    paintWall(!!scrub);
    wall || updateWallTop();
    scrubber.classList.add("shown");
    clearTimeout(scrubTimer);
    scrubTimer = setTimeout(() => {
        // Load the pictures as soon as the finger stays somewhere.
        scrub ? paintWall() : scrubber.classList.remove("shown");
    }, scrub ? 150 : 1500);
}

function moveScrubber(event) {
    const y = event.clientY - scrubber.getBoundingClientRect().top - scrub.offset;
    $("content").scrollTop = Math.max(0, Math.min(1, y / wall.track)) * maxScroll();
}

function endScrub() {
    if (scrub) {
        scrub = null;
        scrubber.classList.remove("moving");
        wall && paintWall();
        wallScrolled();
    }
}

scrubber.addEventListener("pointerdown", event => {
    if (event.button > 0 || !wall) {
        return;
    }
    event.preventDefault();
    const handle = scrubber.lastChild.getBoundingClientRect();
    const isHandle = event.clientY >= handle.top - 24 && event.clientY <= handle.top + 24;
    scrub = { offset: isHandle ? event.clientY - handle.top : 0 };
    scrubber.setPointerCapture(event.pointerId);
    scrubber.classList.add("moving");
    moveScrubber(event);
    updateScrubber();
});
scrubber.addEventListener("pointermove", event => scrub && wall && moveScrubber(event));
scrubber.addEventListener("pointerup", endScrub);
scrubber.addEventListener("pointercancel", endScrub);
// The wheel also works above the dates.
scrubber.addEventListener("wheel", event => $("content").scrollBy(0, event.deltaY), { passive: true });

// Other widths need other places for everything.
new ResizeObserver(() => {
    if (!wall || !onPhotos()) {
        return;
    }
    if (wall.width === $("content").clientWidth) {
        return paintWall();
    }
    const item = $("content").scrollTop > 0 ? shown[firstVisible()] : null;
    renderFiles();
    item && scrollWall(wall.tiles[shown.indexOf(item)].y);
}).observe($("content"));

function leaveWall() {
    wall = scrub = null;
    scrubber.hidden = true;
    document.body.classList.remove("plain");
}

// Years.

// Photos from different parts of the year. Favorites are probably good ones.
function yearPictures(items) {
    const usable = items.filter(item => hasThumbnail(item) && !isVideo(item) || !home.device.pictures && isImage(item));
    const favorites = usable.filter(isFavorite).slice(0, 3);
    const other = usable.filter(item => !favorites.includes(item));
    const missing = Math.min(3 - favorites.length, other.length);
    return [...favorites, ...Array.from({ length: missing }, (_, i) => other[Math.floor((i + .5) * other.length / missing)])];
}

function photoYears() {
    return el("div.years", {}, [...arrangedPhotos().headings.values()].map(headings => {
        const heading = headings.find(({ isFolder }) => !isFolder);
        if (!heading) {
            return null;
        }
        const items = headingItems({ start: heading.start, count: heading.count });
        const pictures = yearPictures(items);
        const first = items[0];
        const card = el("button.year", { type: "button", "aria-label": heading.text + ", " + countPhotos(items), onclick: () => {
            setPhotoView({ period: "month" });
            showStart(shown.indexOf(first));
        } },
        el("span.pictures.n" + pictures.length, {}, pictures.length ? pictures.map((item, i) => el("span.picture", {}, thumbnail(item, i ? "/photo" : "/cover")))
            : el("span.picture", {}, icon("image"))),
        el("b", {}, heading.text), el("span", {}, countPhotos(items)));
        card.firstPhoto = first;
        return card;
    }).filter(Boolean));
}

// The bar with the periods, and everything else that can be chosen.

function wallBar() {
    const others = [!compact.matches && iconButton("Albums", "album", showAlbums),
        !compact.matches && iconButton("Actualiser (F5)", "refresh", refresh)];
    if (onFolders()) {
        return el("div.wall-bar", {}, others);
    }
    const { period } = photoView();
    const choice = (label, value, isActive) => el("button", { type: "button", "aria-pressed": String(isActive), onclick: () => isActive && period === value || setPeriod(value) }, label);
    const filter = iconButton("Filtrer", "filter", showPhotoFilters);
    filter.classList.toggle("marked", isFiltered());
    return el("div.wall-bar", {},
        el("div.periods", { role: "group", "aria-label": "Regrouper par" },
            choice("Années", "year", period === "year"),
            choice("Mois", "month", period === "month" || period === "none"),
            choice(period === "week" ? "Semaines" : "Jours", "day", period === "day" || period === "week")),
        filter, others);
}

function showPhotoFilters() {
    const dialog = new Dialog(".filters");
    const body = el("div.body");
    const main = button("main", "", () => dialog.close());
    const reset = button("text", "Retirer les filtres", () => change(() => setPhotoFilter(NO_FILTER)));

    const change = action => {
        action();
        update();
    };
    const group = (title, choices) => el("fieldset", {}, el("legend", {}, title), el("div.choices", {}, choices.filter(Boolean).map(([label, isActive, action]) =>
        el("button.chip", { type: "button", "aria-pressed": String(isActive), onclick: () => change(action) }, label))));
    const list = (title, value, options, action) => el("label.field", {}, title, el("select", { "aria-label": title, onchange: event => change(() => action(event.target.value || null)) },
        options.map(([id, label]) => el("option", { value: id ?? "", selected: id === value }, label))));

    const update = () => {
        const view = photoView();
        const { saved, where, folder, favorites, kind, album } = photoFilter;
        const places = photoPlaces();
        const isThere = where && places[where][2];
        const isMain = mainPhotos();
        const folders = counted(listing.items.filter(item => isMain(item) && (!isThere || isThere(item))), item => item.parent)
            .map(([id, count]) => [id, pathText(id) + " (" + count.toLocaleString("fr") + ")"])
            .sort((a, b) => collator.compare(a[1], b[1]));
        const focused = body.contains(document.activeElement) && (document.activeElement.ariaLabel || document.activeElement.textContent);
        const parent = [...body.children].findIndex(part => part.contains(document.activeElement));

        body.replaceChildren(...[
            hasClouds() && group("Afficher", [
                ["Toutes", saved === null, () => setPhotoFilter({ saved: null })],
                ["Sauvegardées", saved === true, () => setPhotoFilter({ saved: true })],
                ["Pas sauvegardées", saved === false, () => setPhotoFilter({ saved: false })],
            ]),
            group("Regrouper par", Object.entries(PERIODS).map(([period, label]) => [label, view.period === period, () => setPhotoView({ period })])),
            group("Ordre", [
                ["Plus récentes d'abord", !view.oldest, () => setPhotoView({ oldest: false })],
                ["Plus anciennes d'abord", view.oldest, () => setPhotoView({ oldest: true })],
                view.period !== "year" && !openedFolder() && ["Classer par dossier", view.byFolder, () => setPhotoView({ byFolder: !view.byFolder })],
            ]),
            group("Type", [
                ["Tout", !kind, () => setPhotoFilter({ kind: null })],
                ...Object.entries(KINDS).map(([key, [label]]) => [label, kind === key, () => setPhotoFilter({ kind: key })]),
                (home.favorites.length > 0 || favorites) && ["Favoris", favorites, () => setPhotoFilter({ favorites: !favorites })],
            ]),
            // These are for everything, and not for a single folder.
            !openedFolder() && group("Lieu", [
                ["Partout", !where, () => setPhotoFilter({ where: null, folder: null })],
                ...Object.entries(places).map(([key, [label]]) => [label, where === key, () => setPhotoFilter({ where: key, folder: null })]),
            ]),
            !openedFolder() && list("Dossier", folder, [[null, "Tous les dossiers"], ...folders], id => setPhotoFilter({ folder: id })),
            !openedFolder() && albums.length > 0 && list("Album", album, [[null, "Toutes les photos"], ...albums.map(({ id, name }) => [id, name])], id => setPhotoFilter({ album: id })),
        ].filter(Boolean));
        main.firstChild.textContent = shown.length ? "Voir " + countPhotos(shown) : "Fermer";
        reset.disabled = !isFiltered();
        if (focused && parent >= 0) {
            [...body.children[parent]?.querySelectorAll("button, select") ?? []].find(control => (control.ariaLabel || control.textContent) === focused)?.focus();
        }
    };
    dialog.show("Filtrer", body, [reset, main]);
    update();
}

// What is filtered must be visible, otherwise photos would seem to be missing.
function activeFilters() {
    if (!onPhotos() || !isFiltered()) {
        return null;
    }
    const { saved, where, folder, favorites, kind } = photoFilter;
    const chip = (label, change) => el("button.chip", { type: "button", "aria-label": "Retirer le filtre : " + label, onclick: () => setPhotoFilter(change) },
        el("span", {}, label), icon("close"));
    return el("div.chips", {}, [
        saved !== null && chip(saved ? "Sauvegardées" : "Pas sauvegardées", { saved: null }),
        kind && chip(KINDS[kind][0], { kind: null }),
        favorites && chip("Favoris", { favorites: false }),
        where && chip(photoPlaces()[where][0], { where: null }),
        folder && chip(nameOf(folder) || placeOf(folder)?.name || folder, { folder: null }),
        currentAlbum() && chip("Album « " + currentAlbum().name + " »", { album: null }),
    ].filter(Boolean));
}
