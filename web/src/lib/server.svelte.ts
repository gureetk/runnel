// SPDX-License-Identifier: GPL-3.0-or-later
// The server that served the page, as GET /server describes it, asked for
// again every 5 s until it answers.
import { api, setPageVersion, type ServerInfo } from './api.ts'

class Server {
  info = $state<ServerInfo | null>(null)

  async load() {
    try {
      this.info = await api.server()
      setPageVersion(this.info.version)
    } catch {
      setTimeout(() => this.load(), 5000)
    }
  }

  // setUp records that the first person exists, at once, so that the page
  // goes on to the first run's next step rather than back to its first.
  setUp() {
    if (this.info) this.info = { ...this.info, setup_done: true }
  }
}

export const server = new Server()
