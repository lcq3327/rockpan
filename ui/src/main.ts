import { createApp } from 'vue'
import './styles/tokens.css'
import './styles/base.css'
import App from './App.vue'

const el = document.getElementById('app')
if (el) {
  createApp(App).mount(el)
}
