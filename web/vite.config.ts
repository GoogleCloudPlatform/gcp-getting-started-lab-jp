import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Output goes to web/dist; the image build copies it into internal/factory/static (embedded by factory).
export default defineConfig({
  plugins: [react()],
  build: { outDir: 'dist', emptyOutDir: true, chunkSizeWarningLimit: 1500 },
  server: { proxy: { '/api': { target: 'http://localhost:8080', ws: true } } },
})
