// SPDX-License-Identifier: GPL-3.0-or-later
// The design system's icons (D55), as data: each a list of SVG elements on a 24-unit
// grid, drawn by components/Icon.svelte with a 2-unit stroke in the text's colour, round
// caps and joins. Only the icons the pages use are here.

export type Shape = readonly (readonly [tag: 'path' | 'circle' | 'rect', attrs: Readonly<Record<string, string>>])[]

export const check: Shape = [['path', { d: 'm5 12.5 4.5 4.5L19 7.5' }]]
export const chevL: Shape = [['path', { d: 'M15 6l-6 6 6 6' }]]
export const chevR: Shape = [['path', { d: 'm9 5 7 7-7 7' }]]
export const close: Shape = [['path', { d: 'M6 6l12 12M18 6 6 18' }]]
export const cloudOff: Shape = [['path', { d: 'M4 4l16 16M8 8.5A5 5 0 0 0 6.5 18H17M19.5 15.5A3.5 3.5 0 0 0 16 11.5h-.5a6 6 0 0 0-5.5-4' }]]
export const films: Shape = [['rect', { x: '4', y: '4', width: '16', height: '16', rx: '2.5' }], ['path', { d: 'M8.5 4v16M15.5 4v16M4 9h4.5M4 15h4.5M15.5 9H20M15.5 15H20' }]]
export const folder: Shape = [['path', { d: 'M3 7.5A1.5 1.5 0 0 1 4.5 6H9l2 2.5h8.5A1.5 1.5 0 0 1 21 10v7.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z' }]]
export const home: Shape = [['path', { d: 'M4 10.5 12 4l8 6.5V19a1 1 0 0 1-1 1h-4.5v-5.5h-5V20H5a1 1 0 0 1-1-1z' }]]
export const library: Shape = [['path', { d: 'M5 4v16M10 4v16M14.5 4.6l4.8 15' }]]
export const list: Shape = [['path', { d: 'M7 4h10a1 1 0 0 1 1 1v15l-6-4-6 4V5a1 1 0 0 1 1-1z' }]]
export const plus: Shape = [['path', { d: 'M12 5v14M5 12h14' }]]
export const refresh: Shape = [['path', { d: 'M19 12a7 7 0 1 1-2.05-4.95' }], ['path', { d: 'M19.5 4.5V8.5h-4' }]]
export const search: Shape = [['circle', { cx: '10.5', cy: '10.5', r: '6' }], ['path', { d: 'm15 15 5 5' }]]
export const server: Shape = [['rect', { x: '4', y: '4', width: '16', height: '7', rx: '2' }], ['rect', { x: '4', y: '13', width: '16', height: '7', rx: '2' }], ['path', { d: 'M8 7.5h.01M8 16.5h.01' }]]
export const settings: Shape = [['path', { d: 'M4 7h9M17 7h3M4 12h3M11 12h9M4 17h11M19 17h1' }], ['circle', { cx: '15', cy: '7', r: '2' }], ['circle', { cx: '9', cy: '12', r: '2' }], ['circle', { cx: '17', cy: '17', r: '2' }]]
export const shows: Shape = [['rect', { x: '3', y: '5', width: '18', height: '12', rx: '2.5' }], ['path', { d: 'M8.5 20h7' }]]
export const signout: Shape = [['path', { d: 'M10 4H5a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1h5' }], ['path', { d: 'm15 8 4 4-4 4M19 12H9' }]]
export const warning: Shape = [['path', { d: 'M12 4 2.8 19.5h18.4z' }], ['path', { d: 'M12 10v4M12 17h.01' }]]
