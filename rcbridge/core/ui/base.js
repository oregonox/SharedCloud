// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

"use strict";

// Functions of the app. Windows provides them as window.go and Android as
// window.mesdrives. In the tests, there is no window that provides them.
const native = window.go?.main?.Bridge;
const android = window.mesdrives;

// Android can only answer later.
const waitingCalls = new Map();
let lastCall = 0;

function callAndroid(method, data) {
    return new Promise(resolve => {
        waitingCalls.set(++lastCall, resolve);
        android.call(lastCall, method, data);
    });
}

function appReply(id, output) {
    waitingCalls.get(id)?.(output);
    waitingCalls.delete(id);
}

let appEvent = () => {};

async function call(method, input = {}) {
    const data = JSON.stringify(input);
    const output = native ? await native.Call(method, data)
        : android ? await callAndroid(method, data)
        : await (await fetch("/call?method=" + method, { method: "POST", body: data })).text();
    const { result, error } = JSON.parse(output);
    if (error) {
        throw new Error(error);
    }
    return result;
}

function listen(handlers) {
    if (native) {
        for (const event in handlers) {
            window.runtime.EventsOn(event, handlers[event]);
        }
    } else if (android) {
        appEvent = (event, data) => handlers[event]?.(data);
        android.ready();
    } else {
        new EventSource("/events").onmessage = message => {
            const [event, data] = JSON.parse(message.data);
            handlers[event]?.(data);
        };
    }
}

// Small screens and tablets show the same things in another way.
const compact = matchMedia("(max-width: 700px), (pointer: coarse)");
// Whether the user normally uses fingers instead of a mouse.
const touch = matchMedia("(pointer: coarse)");

const $ = id => document.getElementById(id);

// Names of files are only ever used as text, never as HTML.
function el(tag, options = {}, ...children) {
    const [name, ...classes] = tag.split(".");
    const element = document.createElement(name || "div");
    element.className = classes.join(" ");
    for (const [key, value] of Object.entries(options)) {
        if (value === undefined) {
            continue;
        } else if (key.startsWith("on")) {
            element.addEventListener(key.slice(2), value);
        } else if (key in element && key !== "list") {
            element[key] = value;
        } else if (value !== false) {
            element.setAttribute(key, value);
        }
    }
    element.append(...children.flat().filter(child => child !== null && child !== undefined && child !== false));
    return element;
}

const ICONS = {
    access: "M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6h1.9c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2zm0 12H6V10h12v10zm-6-3c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2z",
    all: "M3 5h2V3c-1.1 0-2 .9-2 2zm0 8h2v-2H3v2zm4 8h2v-2H7v2zM3 9h2V7H3v2zm10-6h-2v2h2V3zm6 0v2h2c0-1.1-.9-2-2-2zM5 21v-2H3c0 1.1.9 2 2 2zm-2-4h2v-2H3v2zM9 3H7v2h2V3zm2 18h2v-2h-2v2zm8-8h2v-2h-2v2zm0 8c1.1 0 2-.9 2-2h-2v2zm0-12h2V7h-2v2zm0 8h2v-2h-2v2zm-4 4h2v-2h-2v2zm0-16h2V3h-2v2zM7 17h10V7H7v10zm2-8h6v6H9V9z",
    add: "M19 13h-6v6h-2v-6H5v-2h6V5h2v6h6v2z",
    back: "M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z",
    camera: "M12 8.8a3.2 3.2 0 1 0 0 6.4 3.2 3.2 0 0 0 0-6.4zM9 2 7.17 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V6c0-1.1-.9-2-2-2h-3.17L15 2H9zm3 15c-2.76 0-5-2.24-5-5s2.24-5 5-5 5 2.24 5 5-2.24 5-5 5z",
    chevron: "M10 6 8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z",
    close: "M19 6.41 17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z",
    "cloud-off": "M19.35 10.04C18.67 6.59 15.64 4 12 4c-1.48 0-2.85.43-4.01 1.17l1.46 1.46C10.21 6.23 11.08 6 12 6c3.04 0 5.5 2.46 5.5 5.5v.5H19c1.66 0 3 1.34 3 3 0 1.13-.64 2.11-1.56 2.62l1.45 1.45C23.16 18.16 24 16.68 24 15c0-2.64-2.05-4.78-4.65-4.96zM3 5.27l2.75 2.74C2.56 8.15 0 10.77 0 14c0 3.31 2.69 6 6 6h11.73l2 2L21 20.73 4.27 4 3 5.27zM7.73 10l8 8H6c-2.21 0-4-1.79-4-4s1.79-4 4-4h1.73z",
    cloud: "M19.35 10.04C18.67 6.59 15.64 4 12 4 9.11 4 6.6 5.64 5.35 8.04 2.34 8.36 0 10.91 0 14c0 3.31 2.69 6 6 6h13c2.76 0 5-2.24 5-5 0-2.64-2.05-4.78-4.65-4.96z",
    copy: "M16 1H4c-1.1 0-2 .9-2 2v14h2V3h12V1zm3 4H8c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h11c1.1 0 2-.9 2-2V7c0-1.1-.9-2-2-2zm0 16H8V7h11v14z",
    crop: "M17 15h2V7c0-1.1-.9-2-2-2H9v2h8v8zM7 17V1H5v4H1v2h4v10c0 1.1.9 2 2 2h10v4h2v-4h4v-2H7z",
    cut: "M9.64 7.64c.23-.5.36-1.05.36-1.64 0-2.21-1.79-4-4-4S2 3.79 2 6s1.79 4 4 4c.59 0 1.14-.13 1.64-.36L10 12l-2.36 2.36C7.14 14.13 6.59 14 6 14c-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4c0-.59-.13-1.14-.36-1.64L12 14l7 7h3v-1L9.64 7.64zM6 8c-1.1 0-2-.89-2-2s.9-2 2-2 2 .89 2 2-.9 2-2 2zm0 12c-1.1 0-2-.89-2-2s.9-2 2-2 2 .89 2 2-.9 2-2 2zm13-17-6 6 2 2 7-7V3z",
    delete: "M6 19c0 1.1.9 2 2 2h8c1.1 0 2-.9 2-2V7H6v12zM19 4h-3.5l-1-1h-5l-1 1H5v2h14V4z",
    desktop: "M21 2H3c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h7l-2 3v1h8v-1l-2-3h7c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2zm0 12H3V4h18v10z",
    download: "M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z",
    drive: "M2 20h20v-4H2v4zm2-3h2v2H4v-2zM2 4v4h20V4H2zm4 3H4V5h2v2zm-4 7h20v-4H2v4zm2-3h2v2H4v-2z",
    edit: "M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25zM20.71 7.04c.39-.39.39-1.02 0-1.41l-2.34-2.34c-.39-.39-1.02-.39-1.41 0l-1.83 1.83 3.75 3.75 1.83-1.83z",
    eye: "M12 4.5C7 4.5 2.73 7.61 1 12c1.73 4.39 6 7.5 11 7.5s9.27-3.11 11-7.5c-1.73-4.39-6-7.5-11-7.5zM12 17c-2.76 0-5-2.24-5-5s2.24-5 5-5 5 2.24 5 5-2.24 5-5 5zm0-8c-1.66 0-3 1.34-3 3s1.34 3 3 3 3-1.34 3-3-1.34-3-3-3z",
    file: "M14 2H6c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V8l-6-6zm2 16H8v-2h8v2zm0-4H8v-2h8v2zm-3-5V3.5L18.5 9H13z",
    folder: "M10 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z",
    grid: "M3 11h8V3H3v8zm0 10h8v-8H3v8zm10 0h8v-8h-8v8zm0-18v8h8V3h-8z",
    list: "M4 14h4v-4H4v4zm0 5h4v-4H4v4zM4 9h4V5H4v4zm5 5h12v-4H9v4zm0 5h12v-4H9v4zM9 5v4h12V5H9z",
    image: "M21 19V5c0-1.1-.9-2-2-2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2zM8.5 13.5l2.5 3.01L14.5 12l4.5 6H5l3.5-4.5z",
    lock: "M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2zm-6 9c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2zm3.1-9H8.9V6c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2z",
    more: "M12 8c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2zm0 2c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm0 6c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2z",
    share: "M18 16.08c-.76 0-1.44.3-1.96.77L8.91 12.7c.05-.23.09-.46.09-.7s-.04-.47-.09-.7l7.05-4.11c.54.5 1.25.81 2.04.81 1.66 0 3-1.34 3-3s-1.34-3-3-3-3 1.34-3 3c0 .24.04.47.09.7L8.04 9.81C7.5 9.31 6.79 9 6 9c-1.66 0-3 1.34-3 3s1.34 3 3 3c.79 0 1.5-.31 2.04-.81l7.12 4.16c-.05.21-.08.43-.08.65 0 1.61 1.31 2.92 2.92 2.92s2.92-1.31 2.92-2.92-1.31-2.92-2.92-2.92z",
    music: "M12 3v10.55c-.59-.34-1.27-.55-2-.55-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4V7h4V3h-6z",
    offline: "M12 2C6.49 2 2 6.49 2 12s4.49 10 10 10 10-4.49 10-10S17.51 2 12 2zm-1 8V6h2v4h3l-4 4-4-4h3zm6 7H7v-2h10v2z",
    open: "M19 19H5V5h7V3H5c-1.11 0-2 .9-2 2v14c0 1.1.89 2 2 2h14c1.1 0 2-.9 2-2v-7h-2v7zM14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3h-7z",
    move: "M10 9h4V6h3l-5-5-5 5h3v3zm-1 1H6V7l-5 5 5 5v-3h3v-4zm14 2-5-5v3h-3v4h3v3l5-5zm-9 3h-4v3H7l5 5 5-5h-3v-3z",
    phone: "M17 1.01 7 1c-1.1 0-2 .9-2 2v18c0 1.1.9 2 2 2h10c1.1 0 2-.9 2-2V3c0-1.1-.9-1.99-2-1.99zM17 19H7V5h10v14z",
    refresh: "M17.65 6.35C16.2 4.9 14.21 4 12 4c-4.42 0-7.99 3.58-7.99 8s3.57 8 7.99 8c3.73 0 6.84-2.55 7.73-6h-2.08c-.82 2.33-3.04 4-5.65 4-3.31 0-6-2.69-6-6s2.69-6 6-6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z",
    search: "M15.5 14h-.79l-.28-.27C15.41 12.59 16 11.11 16 9.5 16 5.91 13.09 3 9.5 3S3 5.91 3 9.5 5.91 16 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z",
    settings: "M19.14 12.94c.04-.3.06-.61.06-.94 0-.32-.02-.64-.07-.94l2.03-1.58c.18-.14.23-.41.12-.61l-1.92-3.32c-.12-.22-.37-.29-.59-.22l-2.39.96c-.5-.38-1.03-.7-1.62-.94l-.36-2.54c-.04-.24-.24-.41-.48-.41h-3.84c-.24 0-.43.17-.47.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96c-.22-.08-.47 0-.59.22L2.74 8.87c-.12.21-.08.47.12.61l2.03 1.58c-.05.3-.09.63-.09.94s.02.64.07.94l-2.03 1.58c-.18.14-.23.41-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32c.12-.22.07-.47-.12-.61l-2.01-1.58zM12 15.6c-1.98 0-3.6-1.62-3.6-3.6s1.62-3.6 3.6-3.6 3.6 1.62 3.6 3.6-1.62 3.6-3.6 3.6z",
    sort: "M3 18h6v-2H3v2zM3 6v2h18V6H3zm0 7h12v-2H3v2z",
    link: "M3.9 12c0-1.71 1.39-3.1 3.1-3.1h4V7H7c-2.76 0-5 2.24-5 5s2.24 5 5 5h4v-1.9H7c-1.71 0-3.1-1.39-3.1-3.1zM8 13h8v-2H8v2zm9-6h-4v1.9h4c1.71 0 3.1 1.39 3.1 3.1s-1.39 3.1-3.1 3.1h-4V17h4c2.76 0 5-2.24 5-5s-2.24-5-5-5z",
    star: "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.61L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21z",
    sync: "M12 4V1L8 5l4 4V6c3.31 0 6 2.69 6 6 0 1.01-.25 1.97-.7 2.8l1.46 1.46C19.54 15.03 20 13.57 20 12c0-4.42-3.58-8-8-8zm0 14c-3.31 0-6-2.69-6-6 0-1.01.25-1.97.7-2.8L5.24 7.74C4.46 8.97 4 10.43 4 12c0 4.42 3.58 8 8 8v3l4-4-4-4v3z",
    turn: "M15.55 5.55 11 1v3.07C7.06 4.56 4 7.92 4 12s3.05 7.44 7 7.93v-2.02c-2.84-.48-5-2.94-5-5.91s2.16-5.43 5-5.91V10l4.55-4.45zM19.93 11c-.17-1.39-.72-2.73-1.62-3.89l-1.42 1.42c.54.75.88 1.6 1.02 2.47h2.02zM13 17.9v2.02c1.39-.17 2.74-.71 3.9-1.61l-1.44-1.44c-.75.54-1.59.89-2.46 1.03zm3.89-2.42 1.42 1.41c.9-1.16 1.45-2.5 1.62-3.89h-2.02c-.14.87-.48 1.72-1.02 2.48z",
    text: "M5 4v3h5.5v12h3V7H19V4z",
    check: "M19 3H5c-1.11 0-2 .9-2 2v14c0 1.1.89 2 2 2h14c1.11 0 2-.9 2-2V5c0-1.1-.89-2-2-2zm-9 14-5-5 1.41-1.41L10 14.17l7.59-7.59L19 8l-9 9z",
    filter: "M10 18h4v-2h-4v2zM3 6v2h18V6H3zm3 7h12v-2H6v2z",
    "check-off": "M19 5v14H5V5h14m0-2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2z",
    highlight: "M6 14l3 3v5h6v-5l3-3V9H6v5zm5-12h2v3h-2zM3.5 5.88l1.41-1.41 2.12 2.12L5.62 8zm13.46.71 2.12-2.12 1.41 1.41L18.38 8z",
    draw: "M4.59 6.89c.7-.71 1.4-1.35 1.71-1.22.5.2 0 1.03-.3 1.52-.25.42-2.86 3.89-2.86 6.31 0 1.28.48 2.34 1.34 2.98.75.56 1.74.73 2.64.46 1.07-.31 1.95-1.4 3.06-2.77 1.21-1.49 2.83-3.44 4.08-3.44 1.63 0 1.65 1.01 1.76 1.79-3.78.64-5.38 3.67-5.38 5.37s1.44 3.09 3.21 3.09c1.63 0 4.29-1.33 4.69-6.1H21v-2.5h-2.47c-.15-1.65-1.09-4.2-4.03-4.2-2.25 0-4.18 1.91-4.94 2.84-.58.73-2.06 2.48-2.29 2.72-.25.3-.68.84-1.11.84-.45 0-.72-.83-.36-1.92.35-1.09 1.4-2.86 1.85-3.52.78-1.14 1.3-1.92 1.3-3.28C8.95 3.69 7.31 3 6.44 3 5.12 3 3.97 4 3.72 4.25c-.36.36-.66.66-.88.93zm9.29 11.66c-.31 0-.74-.26-.74-.72 0-.6.73-2.2 2.87-2.76-.3 2.69-1.43 3.48-2.13 3.48z",
    up: "M7.41 15.41 12 10.83l4.59 4.58L18 14l-6-6-6 6z",
    down: "M7.41 8.59 12 13.17l4.59-4.58L18 10l-6 6-6-6z",
    undo: "M12.5 8c-2.65 0-5.05.99-6.9 2.6L2 7v9h9l-3.62-3.62c1.39-1.16 3.16-1.88 5.12-1.88 3.54 0 6.55 2.31 7.6 5.5l2.37-.78C21.08 11.03 17.15 8 12.5 8z",
    video: "M17 10.5V7c0-.55-.45-1-1-1H4c-.55 0-1 .45-1 1v10c0 .55.45 1 1 1h12c.55 0 1-.45 1-1v-3.5l4 4v-11l-4 4z",
    pause: "M6 19h4V5H6v14zm8-14v14h4V5h-4z",
    sound: "M3 9v6h4l5 5V4L7 9H3zm13.5 3A4.5 4.5 0 0 0 14 7.97v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z",
    muted: "M16.5 12A4.5 4.5 0 0 0 14 7.97v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51A8.8 8.8 0 0 0 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3 3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06a8.99 8.99 0 0 0 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4 9.91 6.09 12 8.18V4z",
    turnback: "M7.11 8.53 5.7 7.11A7.93 7.93 0 0 0 4.07 11h2.02c.14-.87.49-1.72 1.02-2.47zM6.09 13H4.07c.17 1.39.72 2.73 1.62 3.89l1.41-1.42A5.9 5.9 0 0 1 6.09 13zm1.01 5.32A7.9 7.9 0 0 0 11 19.93v-2.02a5.9 5.9 0 0 1-2.46-1.02L7.1 18.32zM13 4.07V1L8.45 5.55 13 10V6.09a5.99 5.99 0 0 1 0 11.82v2.02a8 8 0 0 0 0-15.86z",
    mirror: "M15 21h2v-2h-2v2zm4-12h2V7h-2v2zM3 5v14a2 2 0 0 0 2 2h4v-2H5V5h4V3H5a2 2 0 0 0-2 2zm16-2v2h2a2 2 0 0 0-2-2zm-8 20h2V1h-2v22zm8-6h2v-2h-2v2zM15 5h2V3h-2v2zm4 8h2v-2h-2v2zm0 8a2 2 0 0 0 2-2h-2v2z",
    play: "M8 5v14l11-7z",
    album: "M22 16V4c0-1.1-.9-2-2-2H8c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2zm-11-4 2.03 2.71L16 11l4 5H8l3-4zM2 6v14c0 1.1.9 2 2 2h14v-2H4V6H2z",
    broom: "M16 11h-1V3c0-1.1-.9-2-2-2h-2c-1.1 0-2 .9-2 2v8H8c-2.76 0-5 2.24-5 5v7h18v-7c0-2.76-2.24-5-5-5zm3 10h-2v-3c0-.55-.45-1-1-1s-1 .45-1 1v3h-2v-3c0-.55-.45-1-1-1s-1 .45-1 1v3H9v-3c0-.55-.45-1-1-1s-1 .45-1 1v3H5v-5c0-1.65 1.35-3 3-3h8c1.65 0 3 1.35 3 3v5z",
    arrow: "M11 4v12.17l-5.59-5.58L4 12l8 8 8-8-1.41-1.41L13 16.17V4z",
};

function icon(name) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("d", ICONS[name]);
    svg.append(path);
    return svg;
}

function iconButton(label, iconName, onclick, kind = "") {
    return el("button.icon" + kind, { type: "button", title: label, "aria-label": label, onclick }, icon(iconName));
}

function button(kind, label, onclick, iconName) {
    return el("button" + (kind ? "." + kind : ""), { type: "button", title: iconName ? label : undefined, onclick }, iconName && icon(iconName), el("span.label", {}, label));
}

function plural(count, one, many) {
    // In French, 0 and 1 are both singular.
    return (count < 2 ? one : many).replace("%d", count.toLocaleString("fr"));
}

const sizeFormat = new Intl.NumberFormat("fr", { maximumFractionDigits: 1 });
function formatSize(size) {
    if (size === null || size === undefined || size < 0) {
        return "";
    }
    const units = ["octets", "ko", "Mo", "Go", "To"];
    let unit = 0;
    while (size >= 1000 && unit < units.length - 1) {
        size /= 1000;
        unit++;
    }
    return (unit === 0 ? size : sizeFormat.format(size)) + " " + (unit === 0 && size < 2 ? "octet" : units[unit]);
}

const dateFormat = new Intl.DateTimeFormat("fr", { day: "numeric", month: "short", year: "numeric" });
const timeFormat = new Intl.DateTimeFormat("fr", { dateStyle: "medium", timeStyle: "short" });

const removeUndo = () => document.querySelectorAll(".toast.undo").forEach(old => old.remove());

// A normal message replaces the previous one. Important ones stay longer. The
// action is [label, function].
function toast(message, duration = 5000, action = null) {
    action && removeUndo();
    if (duration === 5000 || action) {
        document.querySelectorAll(".toast.short").forEach(old => old.remove());
    }
    const element = el("div.toast" + (action ? ".undo" : duration === 5000 ? ".short" : ""), {}, message, action && button("text", action[0], () => {
        element.remove();
        action[1]();
    }));
    // Nothing outside of an open dialog can be clicked.
    const dialog = action && [...document.querySelectorAll("dialog[open]")].at(-1);
    (dialog ?? $("toasts")).append(element);
    // Dialogs are above everything that was shown before them.
    $("toasts").hidePopover?.();
    $("toasts").showPopover?.();
    if (duration) {
        setTimeout(() => element.remove(), duration);
    }
    return element;
}

// A dialog that shows other content for every step. Closing it resolves done.
class Dialog {
    constructor(className = "") {
        this.element = el("dialog" + className);
        this.done = new Promise(resolve => this.resolve = resolve);
        this.onclose = null;
        // What going back does.
        this.oncancel = () => this.close();
        this.element.addEventListener("cancel", event => {
            event.preventDefault();
            if (!this.locked) {
                this.oncancel();
            }
        });
        document.body.append(this.element);
        closeMenu();
        this.element.showModal();
    }

    show(title, body, actions = []) {
        this.error = el("p.error", { hidden: true, role: "alert" });
        const main = actions.findLast(action => /main|danger/.test(action.className));
        if (main) {
            // The browser clicks this button when pressing enter in a field.
            main.type = "submit";
        }
        this.element.replaceChildren(el("form", {
            onsubmit: event => event.preventDefault(),
        }, el("h1", {}, title), el("div.body", {}, body, this.error), el("div.actions", {}, actions)));
        this.element.querySelector("input:not([type=radio]):not([type=checkbox]), .actions .main, .actions .text")?.focus();
        return this;
    }

    fail(error) {
        this.error.textContent = error.message ?? error;
        this.error.hidden = !this.error.textContent;
        this.error.scrollIntoView({ block: "nearest" });
    }

    // Disable everything while something is running.
    async run(block) {
        const controls = [...this.element.querySelectorAll("button, input, select")].filter(control => !control.disabled);
        const form = this.element.firstChild;
        const spinner = el("div.waiting", {}, el("span.spinner"), "Veuillez patienter…");
        controls.forEach(control => control.disabled = true);
        this.error.hidden = true;
        this.error.before(spinner);
        this.locked = true;
        try {
            await block();
        } catch (error) {
            if (this.element.firstChild === form) {
                this.fail(error);
            } else {
                toast(error.message);
            }
        } finally {
            this.locked = false;
            spinner.remove();
            controls.forEach(control => control.disabled = false);
        }
    }

    close(value) {
        $("toasts").append(...this.element.querySelectorAll(":scope > .toast"));
        this.onclose?.();
        this.element.close();
        this.element.remove();
        this.resolve(value);
    }
}

// Something that uses the whole window and has several steps.
class Screen {
    constructor(className) {
        this.dialog = new Dialog(".viewer.screen" + className);
    }

    fill(title, onback, action, content, ...tools) {
        this.dialog.oncancel = onback;
        this.dialog.element.replaceChildren(
            el("header", {}, iconButton("Retour", "back", () => this.dialog.locked || onback()), el("h1", {}, title), action),
            content,
            el("div.tools", { hidden: !tools.length }, tools));
    }

    // Nothing else is possible until this is done.
    async run(text, block) {
        if (this.dialog.locked) {
            return false;
        }
        this.dialog.locked = true;
        const cover = el("div.cover", {}, el("div.waiting", { role: "status" }, el("span.spinner"), text));
        this.dialog.element.append(cover);
        try {
            await block();
            return true;
        } catch (error) {
            toast(error.message, 8000);
            return false;
        } finally {
            this.dialog.locked = false;
            cover.remove();
        }
    }
}

// A button with an icon and a word below it.
const toolButton = (label, iconName, onclick, disabled = false) =>
    el("button.tool", { type: "button", onclick, disabled }, icon(iconName), label);

function confirmDialog(title, text, action, danger = true) {
    const dialog = new Dialog();
    dialog.show(title, [].concat(text).map(line => el("p", {}, line)), [
        button("text", "Annuler", () => dialog.close(false)),
        button(danger ? "danger" : "main", action, () => dialog.close(true)),
    ]);
    return dialog.done;
}

function field(label, options = {}, helper = "") {
    const input = el("input", { type: "text", spellcheck: false, autocomplete: "off", ...options });
    return { input, element: el("label.field", {}, label, input, helper && el("span", {}, helper)) };
}

let menu = null;
let scrim = null;

function closeMenu() {
    menu?.remove();
    scrim?.remove();
    menu = scrim = null;
}

// Items are [label, icon, action, shortcut or class]. On small screens, this is
// shown at the bottom.
function openMenu(x, y, items) {
    closeMenu();
    menu = el("div.menu", { role: "menu" }, items.filter(Boolean).map(item => item === "-"
        ? el("hr")
        : el("button" + (item[3] === "warn" ? ".warn" : ""), {
            type: "button",
            role: "menuitem",
            onclick: () => {
                closeMenu();
                item[2]();
            },
        }, icon(item[1]), item[0], item[3] && item[3] !== "warn" && !(compact.matches && item[3].length > 1) && el("kbd", {}, item[3]))));
    if (compact.matches) {
        // This also catches the click, so that it doesn't hit what is behind.
        scrim = el("div.scrim", { onclick: closeMenu });
        document.body.append(scrim);
    }
    document.body.append(menu);
    if (compact.matches) {
        menu.classList.add("from-below");
        return;
    }
    const { width, height } = menu.getBoundingClientRect();
    menu.style.left = Math.max(4, Math.min(x, innerWidth - width - 4)) + "px";
    menu.style.top = Math.max(4, Math.min(y, innerHeight - height - 4)) + "px";
    menu.querySelector("button").focus({ focusVisible: false });
}

addEventListener("pointerdown", event => {
    if (menu && !scrim && !menu.contains(event.target)) {
        closeMenu();
    }
}, true);
addEventListener("blur", closeMenu);
addEventListener("keydown", event => {
    if (!menu) {
        return;
    }
    const buttons = [...menu.querySelectorAll("button")];
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) {
        const index = buttons.indexOf(document.activeElement);
        buttons[(index + step + buttons.length) % buttons.length].focus();
    } else if (event.key === "Escape") {
        closeMenu();
        $("content").focus();
    } else if (event.key !== "Enter" && event.key !== " " && event.key !== "Tab") {
        return;
    }
    if (event.key !== "Enter" && event.key !== " ") {
        event.preventDefault();
    }
    event.stopImmediatePropagation();
}, true);
