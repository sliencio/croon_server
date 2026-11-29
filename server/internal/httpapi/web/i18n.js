'use strict';

function resolveLanguage(preferences) {
  for (const preference of preferences) {
    const [language, ...subtags] = preference.replaceAll('_', '-').toLowerCase().split('-');
    if (language === 'zh') {
      const script = subtags.find(tag => /^[a-z]{4}$/.test(tag));
      return script === 'hant' || (!script && subtags.some(tag => ['tw', 'hk', 'mo'].includes(tag)))
        ? 'zh-Hant' : 'zh-Hans';
    }
    if (language === 'en' || Object.hasOwn(croonMessages, language)) return language;
  }
  return 'en';
}

const croonLanguageNames = {
  en: 'English',
  'zh-Hans': '简体中文',
  'zh-Hant': '繁體中文',
  es: 'Español',
  hi: 'हिन्दी',
  ar: 'العربية',
  fr: 'Français',
  pt: 'Português',
  ru: 'Русский',
  ja: '日本語',
  de: 'Deutsch',
};
const languageKey = 'croon.language';
let languagePreference = 'system';

try {
  const saved = localStorage.getItem(languageKey);
  if (Object.hasOwn(croonLanguageNames, saved)) languagePreference = saved;
} catch (_) { /* The browser may disable local storage. */ }

function activeLanguage() {
  return languagePreference === 'system'
    ? resolveLanguage([...(navigator.languages || []), navigator.language || ''])
    : languagePreference;
}

let croonLanguage = activeLanguage();

function setLanguagePreference(value) {
  languagePreference = Object.hasOwn(croonLanguageNames, value) ? value : 'system';
  try {
    localStorage.setItem(languageKey, languagePreference);
  } catch (_) { /* Apply the preference for the current page. */ }
  croonLanguage = activeLanguage();
  localizeDocument();
}
const translatedAttributes = ['title', 'placeholder', 'aria-label', 'alt'];
const placeholder = /\{(\d+)\}/g;

function messageFor(source) {
  if (croonLanguage === 'zh-Hans' || !Object.hasOwn(croonMessages.en, source)) return source;
  return croonMessages[croonLanguage]?.[source] ?? croonMessages.en[source];
}

function formatMessage(source, args) {
  return args.length
    ? source.replace(placeholder, (match, index) => Number(index) < args.length ? String(args[index]) : match)
    : source;
}

function tr(source, ...args) {
  return formatMessage(messageFor(source), args);
}

// Template arguments retain their original HTML escaping and markup.
function htmlText(source, ...args) {
  const escaped = messageFor(source).replace(/[&<>"']/g, char => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  })[char]);
  return formatMessage(escaped, args);
}

// Keep the source strings from index.html so static controls can be relocalized
// without replacing the page, audio element or current session.
const staticText = [];
const staticAttributes = [];
const walker = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
while (walker.nextNode()) {
  const node = walker.currentNode;
  const source = node.data.trim();
  if (Object.hasOwn(croonMessages.en, source)) staticText.push([node, node.data, source]);
}
for (const element of document.querySelectorAll(translatedAttributes.map(attr => `[${attr}]`).join(','))) {
  for (const attr of translatedAttributes) {
    const source = element.getAttribute(attr);
    if (Object.hasOwn(croonMessages.en, source)) staticAttributes.push([element, attr, source]);
  }
}

function localizeDocument() {
  document.documentElement.lang = croonLanguage;
  document.documentElement.dir = croonLanguage === 'ar' ? 'rtl' : 'ltr';
  for (const [node, original, source] of staticText) {
    node.data = original.replace(source, () => tr(source));
  }
  for (const [element, attr, source] of staticAttributes) {
    element.setAttribute(attr, tr(source));
  }
}

localizeDocument();
