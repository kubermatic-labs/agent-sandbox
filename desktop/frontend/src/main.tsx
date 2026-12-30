import '@fontsource/roboto/latin-400.css';
import '@fontsource/roboto/latin-500.css';
import '@fontsource/roboto/latin-700.css';
import '@fontsource/ubuntu/latin-500.css';
import '@fontsource/ubuntu/latin-700.css';
import './style.css';

import { BrandProvider, ThemeProvider } from '@kubermatic/ui-kit';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

import { App } from './App';

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrandProvider brand={{ name: 'agent-sandbox', logo: <span className="font-bold">agent-sandbox</span>, href: '#' }}>
      <ThemeProvider defaultTheme="system">
        <App />
      </ThemeProvider>
    </BrandProvider>
  </StrictMode>,
);
