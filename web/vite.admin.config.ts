import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

export default defineConfig({
  base: '/admin/',
  publicDir: false,
  plugins: [react()],
  build: {
    target: 'es2022',
    outDir: 'dist/admin',
    rollupOptions: { input: 'admin.html' },
  },
});
