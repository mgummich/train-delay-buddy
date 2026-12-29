import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import de from './de.json'
import en from './en.json'

function getInitialLanguage(): 'de' | 'en' {
  try {
    if (localStorage.getItem('vb-lang') === 'en') return 'en'
  } catch {
    // Ignore storage access errors in restricted contexts
  }
  return 'de'
}

export async function switchLanguage(lang: 'de' | 'en'): Promise<void> {
  await i18n.changeLanguage(lang)
  try {
    localStorage.setItem('vb-lang', lang)
  } catch {
    // Ignore storage access errors
  }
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
