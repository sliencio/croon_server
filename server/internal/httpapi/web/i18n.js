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

const croonLanguage = resolveLanguage([...(navigator.languages || []), navigator.language || '']);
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

function localizeDocument() {
  document.documentElement.lang = croonLanguage;
  document.documentElement.dir = croonLanguage === 'ar' ? 'rtl' : 'ltr';
  if (croonLanguage === 'zh-Hans') return;

  const walker = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const node = walker.currentNode;
    const source = node.data.trim();
    if (source) {
      const translated = tr(source);
      if (translated !== source) node.data = node.data.replace(source, () => translated);
    }
  }
  for (const element of document.querySelectorAll(translatedAttributes.map(attr => `[${attr}]`).join(','))) {
    for (const attr of translatedAttributes) {
      const source = element.getAttribute(attr);
      if (source) {
        const translated = tr(source);
        if (translated !== source) element.setAttribute(attr, translated);
      }
    }
  }
}

localizeDocument();
