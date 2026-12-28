// Run npm ci --ignore-scripts and node build.mjs here to refresh the offline bundle.
import { build } from 'esbuild'
import { readFileSync, writeFileSync } from 'node:fs'

const languages = [
  'bash', 'c', 'cpp', 'csharp', 'css', 'diff', 'go', 'java', 'javascript', 'json',
  'kotlin', 'markdown', 'php', 'powershell', 'python', 'ruby', 'rust', 'sql',
  'swift', 'typescript', 'xml', 'yaml',
]
const { metafile } = await build({
  stdin: {
    resolveDir: process.cwd(),
    contents: [
      'export {default as MarkdownIt} from "markdown-it"',
      'import hljs from "highlight.js/lib/core"',
      ...languages.map(lang => 'import ' + lang + ' from "highlight.js/lib/languages/' + lang + '"'),
      ...languages.map(lang => 'hljs.registerLanguage("' + lang + '", ' + lang + ')'),
      'hljs.registerAliases(["vue", "svelte"], {languageName:"xml"})',
      'export {hljs}',
    ].join('\n'),
  },
  bundle: true, minify: true, target: 'es2020', format: 'iife', globalName: 'markdownLib',
  outfile: 'markdown.min.js', metafile: true, legalComments: 'inline',
})
const modules = new Set(Object.keys(metafile.inputs).filter(file => file.startsWith('node_modules/')).map(file => file.split('/')[1]))
const licenses = [...modules].sort().map(name => {
  const folder = 'node_modules/' + name + '/'
  const { version } = JSON.parse(readFileSync(folder + 'package.json'))
  const license = { 'punycode.js': 'LICENSE-MIT.txt', 'uc.micro': 'LICENSE.txt' }[name] || 'LICENSE'
  return name + ' ' + version + '\n\n' + readFileSync(folder + license, 'utf8').trimEnd()
})
writeFileSync('../assets/markdown-licenses.txt', licenses.join('\n\n') + '\n')
