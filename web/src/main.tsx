import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './app'
import { ThemeProvider } from './context/theme_provider'
import { Toaster } from './components/ui/sonner'
import { TooltipProvider } from './components/ui/tooltip'
import './styles/index.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ThemeProvider storageKey='quickwork-theme'>
      <TooltipProvider delayDuration={300}>
        <App />
        <Toaster position='top-center' richColors />
      </TooltipProvider>
    </ThemeProvider>
  </StrictMode>
)
