import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './crystal.css'
import { applyTheme, savedTheme } from './lib/theme'

const root = ReactDOM.createRoot(document.getElementById('root') as HTMLElement)

if (window.location.hash === '#ssh-terminal') {
  applyTheme(savedTheme())
  void import('./terminal/TerminalWindow').then(({ TerminalWindow }) => root.render(<TerminalWindow />))
} else {
  root.render(
    <React.StrictMode>
      <App />
    </React.StrictMode>,
  )
}
