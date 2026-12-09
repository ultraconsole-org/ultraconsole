import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/geist'
import '@fontsource-variable/geist-mono'
import './index.css'
import App from './App.tsx'
import PanelApp from './panel/Shell.tsx'
import { Crash } from './panel/Crash.tsx'

const catalog = location.pathname.startsWith('/componentes')

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    {catalog ? <App /> : <Crash><PanelApp /></Crash>}
  </StrictMode>,
)
