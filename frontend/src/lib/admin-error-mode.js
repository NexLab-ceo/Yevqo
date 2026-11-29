import { writable } from 'svelte/store';

export const errorDisplayMode = writable(true);
export const adminErrorMode = errorDisplayMode;

export function initializeAdminErrorMode() {
    // The shared layout initializes this store from the server-owned public configuration.
}

export function setAdminErrorMode(enabled) {
    errorDisplayMode.set(Boolean(enabled));
}
