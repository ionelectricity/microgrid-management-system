import path from 'path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react-swc'
import { TanStackRouterVite } from '@tanstack/router-plugin/vite'

// https://vite.dev/config/
// In development, /api goes to the dc-ems backend (backend/), which serves
// the API over HTTPS with a self-signed certificate.
const backend = process.env.DCEMS_BACKEND ?? 'https://127.0.0.1:8443'

export default defineConfig({
  base: '/data-centers/',
  plugins: [react(), TanStackRouterVite()],
  server: {
    proxy: {
      '/api': { target: backend, secure: false, ws: true },
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),

      // fix loading all icon chunks in dev mode
      // https://github.com/tabler/tabler-icons/issues/1233
      '@tabler/icons-react': '@tabler/icons-react/dist/esm/icons/index.mjs',
    },
  },
})
