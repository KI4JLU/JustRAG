import { readFileSync } from 'node:fs'
import type { Plugin } from 'vite'

/**
 * Serves a release notes file imported as `*.md?head` as its front matter
 * alone (date and titles), so the app can name every release without bundling
 * every release's text (src/changelog/heads.ts). Needed wherever Vite runs:
 * vite.config.ts, vitest.config.ts and .storybook/vite.config.ts.
 */
export function changelogHeads(): Plugin {
  return {
    name: 'justrag-changelog-heads',
    enforce: 'pre',
    load(id) {
      const [file, query] = id.split('?')
      if (query !== 'head' || !file.endsWith('.md')) return
      this.addWatchFile(file)
      const head = /^---\r?\n[\s\S]*?\r?\n---\r?\n/.exec(readFileSync(file, 'utf8'))?.[0] ?? ''
      return { code: `export default ${JSON.stringify(head)}`, map: null, moduleType: 'js' }
    },
  }
}
