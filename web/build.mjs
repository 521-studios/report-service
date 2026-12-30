// Builds the button for other apps into ../dist: report.js, without React; the
// screenshot code in a chunk of its own, loaded when the button is pressed;
// admin.js, the admin page; and report.css, for both. npm runs it when an app installs this repo. --serve also builds
// the demo page, with a pretend service, and serves it.
import { fileURLToPath } from 'node:url'
import { build, context } from 'esbuild'

const absWorkingDir = fileURLToPath(new URL('..', import.meta.url))
const shared = {
  absWorkingDir,
  bundle: true,
  format: 'esm',
  splitting: true,
  jsx: 'automatic',
  target: ['chrome120', 'firefox121', 'safari17'],
}

if (process.argv.includes('--serve')) {
  const demo = await context({
    ...shared,
    entryPoints: { demo: 'web/demo/demo.jsx' },
    outdir: 'web/demo/dist',
    define: { 'process.env.NODE_ENV': '"development"' },
  })
  await demo.watch()
  const { port } = await demo.serve({ servedir: 'web/demo', host: '127.0.0.1', port: Number(process.env.PORT) || 5190 })
  console.log(`http://127.0.0.1:${port}/`)
} else {
  await build({
    ...shared,
    entryPoints: { report: 'web/src/index.jsx', admin: 'web/src/AdminPage.jsx' },
    outdir: 'dist',
    external: ['react', 'react-dom', 'react/jsx-runtime'],
  })
}
