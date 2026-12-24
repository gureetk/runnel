// SPDX-License-Identifier: GPL-3.0-or-later
// Styled subtitles, drawn by libass compiled to WebAssembly over the video
// (D40): jassub, in a worker, with the file's own fonts. Its script, its
// WebAssembly and its fallback font are files of their own, fetched only
// when a styled track is first shown.
import JASSUB from 'jassub'
import workerUrl from 'jassub/dist/worker/worker.js?worker&url'
import wasmUrl from 'jassub/dist/wasm/jassub-worker.wasm?url'
import modernWasmUrl from 'jassub/dist/wasm/jassub-worker-modern.wasm?url'
import wasmWorkerUrl from 'jassub/dist/wasm/jassub-worker.js?url'
import modernWasmWorkerUrl from 'jassub/dist/wasm/jassub-worker-modern.js?url'
import fallbackFont from 'jassub/dist/default.woff2?url'

export interface Drawn {
  destroy: () => Promise<void>
}

// draw shows a track over a video until it is destroyed. fonts are the
// file's attached fonts, as it holds them.
export function draw(video: HTMLVideoElement, ass: string, fonts: Uint8Array[]): Drawn {
  const j = new JASSUB({
    video,
    subContent: ass,
    fonts,
    workerUrl,
    wasmUrl,
    modernWasmUrl,
    wasmWorkerUrl,
    modernWasmWorkerUrl,
    // What no font of the file's holds falls back to this one. A page asks
    // no one else for fonts, and does not ask for the system's.
    availableFonts: { 'liberation sans': fallbackFont },
    queryFonts: false,
  })
  return { destroy: () => j.destroy() }
}
