// SPDX-License-Identifier: GPL-3.0-or-later
// The administration pages, by the part of their address after /server.
// Each joins the list as it is built. Apart from lib/admin.ts, so that the
// first load, which names them in the browser's title, carries no more.
export const adminPages = [
  { key: '', name: 'Overview' },
  { key: 'libraries', name: 'Libraries' },
  { key: 'people', name: 'People and devices' },
  { key: 'review', name: 'Review and match' },
  { key: 'import', name: 'Import from Jellyfin' },
  { key: 'playback', name: 'Playback' },
  { key: 'about', name: 'About' },
] as const
