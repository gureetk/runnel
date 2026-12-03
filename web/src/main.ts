// SPDX-License-Identifier: GPL-3.0-or-later
// The web interface's entry: its styles, and the app mounted into the page.
import './styles/fonts.css'
import './styles/tokens.css'
import './styles/base.css'
import { mount } from 'svelte'
// The colourway this browser chose, set on the root before the first page.
import './lib/theme.svelte.ts'
import App from './App.svelte'

const target = document.getElementById('app')
if (target) mount(App, { target })
