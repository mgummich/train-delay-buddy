import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import de from './de.json'
import en from './en.json'

function getInitialLanguage(): string {
  try {
    const saved = localStorage.getItem('vb-lang')
    if (saved === 'de' || saved === 'en') return saved
  } catch {
    // Ignore storage access errors in restricted contexts
  }
  return 'de'
}

void i18n.use(initReactI18next).init({
  lng: getInitialLanguage(),
  fallbackLng: 'de',
  resources: {
    de: { translation: de },
    en: { translation: en },
  },
  interpolation: { escapeValue: false },
})

export default i18n
