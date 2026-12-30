import { readFileSync, readdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  base: './',
  resolve: {
    alias: {
      '@': resolve(__dirname, 'src'),
      '@shared': resolve(__dirname, 'shared'),
    },
  },
  plugins: [vue(), tailwindcss(), {
    name: 'gitforge-third-party-licenses',
    generateBundle(_, bundle) {
      const packages = new Map<string, string>()
      for (const chunk of Object.values(bundle)) {
        if (chunk.type !== 'chunk') continue
        for (const id of Object.keys(chunk.modules)) {
          const pkg = id.replaceAll('\\', '/').match(/.*\/node_modules\/((?:@[^/]+\/)?[^/]+)/)
          if (pkg && !id.startsWith('\0')) packages.set(pkg[1], pkg[0])
        }
      }
      const notices = [...packages.keys()].sort().map(name => {
        const dir = packages.get(name)!
        const license = readdirSync(dir).find(f => /^licen[cs]e(?:\..*)?$/i.test(f))
        if (!license) throw Error('Missing license for ' + name)
        return name + '\n' + readFileSync(resolve(dir, license), 'utf8').trimEnd()
      })
      this.emitFile({ type: 'asset', fileName: 'third-party.txt', source: notices.join('\n\n') + '\n' })
    },
  }],
  define: {
    __LOCAL_BUILD_HASH__: JSON.stringify(''),
  },
  clearScreen: false,
  build: {
    outDir: '../static',
    emptyOutDir: true,
    target: 'es2022',
    minify: true,
    sourcemap: false,
    rollupOptions: {
      // @vueuse (pulled in via reka-ui) ships `/* #__PURE__ */` comments whose
      // position Rollup cannot interpret; it drops them safely, so treat that
      // as vendor noise and keep every other warning visible.
      onwarn(warning, warn) {
        if (warning.code === 'INVALID_ANNOTATION' && warning.message.includes('@vueuse')) return
        warn(warning)
      },
      output: {
        // Split the vendor code out of the app chunk: the single 988 kB
        // index chunk tripped the 500 kB size warning, and the heavy
        // third-party deps change far less often than the app source.
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined
          if (id.includes('highlight.js')) return 'hljs'
          if (/[\\/](vue|pinia|@vueuse|reka-ui|motion-v|@lucide|@tanstack)[\\/]/.test(id)) return 'framework'
          return 'vendor'
        },
      },
    },
  },
})
