import { mkdirSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const keepGitkeep = {
  name: 'keep-gitkeep',
  closeBundle() {
    const outDir = resolve(import.meta.dirname, 'dist')
    mkdirSync(outDir, { recursive: true })
    writeFileSync(resolve(outDir, '.gitkeep'), '')
  },
}

export default defineConfig({
  plugins: [react(), tailwindcss(), keepGitkeep],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://localhost:8080',
      '/metrics': 'http://localhost:8080',
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
})
