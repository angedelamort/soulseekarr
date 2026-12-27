import { mount } from 'svelte'
import App from './App.svelte'
import './style.css'

document.addEventListener('contextmenu', event => {
  if (event.target instanceof Element && event.target.closest('input, textarea, select, [contenteditable]')) return
  if (window.getSelection()?.isCollapsed === false) return
  event.preventDefault()
}, true)

mount(App, { target: document.getElementById('app')! })
