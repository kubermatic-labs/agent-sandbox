import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [tailwindcss()],
  // Inlined assets would need a wider content security policy.
  build: { assetsInlineLimit: 0, chunkSizeWarningLimit: 2000 },
  test: { environment: 'jsdom', setupFiles: './src/test-setup.ts' },
});
