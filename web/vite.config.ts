import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// The CCDR server this UI talks to while developing (its phone listener address).
const api = process.env.CCDR_DEV_API || 'http://127.0.0.1:8790';

export default defineConfig({
  plugins: [react()],
  build: {
    target: 'es2022',
    rollupOptions: {
      input: { main: 'index.html', sw: 'src/sw.ts' },
      // The worker must keep one address at the root; everything else is cached for good under a hashed name.
      output: { entryFileNames: c => (c.name === 'sw' ? 'sw.js' : 'assets/[name]-[hash].js') },
    },
  },
  server: { proxy: { '/api': api, '/preview': api, '/p': api, '/logout': api } },
});
