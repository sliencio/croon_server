'use strict';

const appearanceKey = 'croon.appearance';
const systemAppearance = matchMedia('(prefers-color-scheme: light)');
let appearancePreference = 'system';

function applyAppearance() {
  const light = appearancePreference === 'light' ||
    (appearancePreference === 'system' && systemAppearance.matches);
  document.documentElement.dataset.theme = light ? 'light' : 'dark';
  document.querySelector('meta[name="theme-color"]').content = light ? '#f6f6f0' : '#0f1511';
}

try {
  const savedAppearance = localStorage.getItem(appearanceKey);
  if (savedAppearance === 'light' || savedAppearance === 'dark') appearancePreference = savedAppearance;
} catch (_) { /* Apply the system preference when storage is unavailable. */ }

function setAppearancePreference(value) {
  appearancePreference = value === 'light' || value === 'dark' ? value : 'system';
  try {
    localStorage.setItem(appearanceKey, appearancePreference);
  } catch (_) { /* Keep the preference on the current page. */ }
  applyAppearance();
}

systemAppearance.addEventListener('change', () => {
  if (appearancePreference === 'system') applyAppearance();
});
applyAppearance();
