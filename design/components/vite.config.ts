import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 4322,
    strictPort: true,
    // En desarrollo la API la sirve el binario de Go. Sin changeOrigin, para que el panel vea el mismo origen.
    proxy: { '/api': 'http://localhost:8800' },
  },
})
