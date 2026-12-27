import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const outDir = path.resolve(__dirname, '../public/avatars');
fs.mkdirSync(outDir, { recursive: true });

const SLOTS = [...'abcdefghijklmnopqrstuvwxyz', ...'0123456789'];

const BACKGROUNDS = [
  '#A2F9DB', // mint-soft
  '#FFF367', // lemon
  '#D9B7FA', // lilac
  '#FDE2E6', // blush
  '#56EBC0', // mint
  '#FFF7A8', // lemon-soft
  '#E8D5FD', // lilac-soft
  '#CDEEFF', // sky-soft
  '#FFE2C2', // peach-soft
  '#D7F9E8', // success-bg
];

const BG_PATTERNS = ['dots', 'rays', 'stars', 'stripes', 'bubbles', 'plain'];
const SKIN_TONES = ['#FFE0C2', '#F7C9A3', '#E6B089', '#C98A63', '#A66E4E', '#FBE5D0'];
const HAIR_COLORS = ['#181818', '#3B2820', '#5A3A29', '#2C1D38', '#4A2C2A', '#1F2937', '#6E473B', '#8B5E3C'];
const SHIRT_COLORS = ['#56EBC0', '#FFF367', '#D9B7FA', '#FF8FA3', '#60A5FA', '#34D399', '#FDBA74', '#A78BFA', '#FFFBF2', '#F87171'];
const ACCENT_COLORS = ['#FFF367', '#56EBC0', '#D9B7FA', '#3B82F6', '#FF6B7F', '#10B981', '#F59E0B', '#A855F7'];

const HAIR_STYLES = [
  'hijab',
  'bob',
  'curly',
  'spiky',
  'buns',
  'ponytail',
  'wavy',
  'cap',
  'beanie',
  'headband',
  'sidepart',
  'fade',
];

const OUTFIT_STYLES = ['tee', 'collar', 'hoodie', 'stripes', 'overalls', 'scarf'];
const EYE_STYLES = ['dot', 'round_glasses', 'square_glasses', 'sunglasses', 'sparkle', 'wink'];
const MOUTH_STYLES = ['smile', 'grin', 'cheer', 'calm', 'cat', 'oh'];

function renderPattern(kind, idx) {
  const c = '#10100F';
  if (kind === 'dots') {
    return `<g opacity="0.14" fill="${c}">
      <circle cx="10" cy="10" r="2"/><circle cx="26" cy="8" r="1.6"/><circle cx="54" cy="12" r="2.2"/>
      <circle cx="8" cy="28" r="1.8"/><circle cx="56" cy="30" r="1.6"/><circle cx="12" cy="46" r="1.5"/>
    </g>`;
  }
  if (kind === 'stars') {
    return `<g opacity="0.22" fill="#FFFFFF" stroke="${c}" stroke-width="1.2">
      <path d="M11 8 L12.5 11.5 L16 12 L13 14.5 L13.8 18 L11 16 L8.2 18 L9 14.5 L6 12 L9.5 11.5 Z"/>
      <circle cx="53" cy="14" r="2.8"/>
      <path d="M52 38 L53.2 40.5 L56 41 L53.8 42.8 L54.4 45.5 L52 44 L49.6 45.5 L50.2 42.8 L48 41 L50.8 40.5 Z"/>
    </g>`;
  }
  if (kind === 'rays') {
    const rot = (idx * 17) % 30;
    return `<g opacity="0.1" fill="${c}" transform="rotate(${rot} 32 32)">
      <polygon points="32,32 -4,-4 12,-4"/><polygon points="32,32 52,-4 68,-4"/>
      <polygon points="32,32 -4,26 -4,40"/><polygon points="32,32 68,26 68,40"/>
    </g>`;
  }
  if (kind === 'stripes') {
    return `<g opacity="0.1" stroke="${c}" stroke-width="3">
      <line x1="-4" y1="16" x2="20" y2="-4"/><line x1="40" y1="-4" x2="68" y2="20"/>
      <line x1="-4" y1="36" x2="18" y2="18"/><line x1="48" y1="20" x2="68" y2="38"/>
    </g>`;
  }
  if (kind === 'bubbles') {
    return `<g opacity="0.2" fill="#FFFFFF" stroke="${c}" stroke-width="1.4">
      <circle cx="11" cy="14" r="4.5"/><circle cx="53" cy="12" r="3.2"/><circle cx="55" cy="33" r="4"/>
      <circle cx="9" cy="36" r="2.6"/>
    </g>`;
  }
  return '';
}

function renderOutfit(style, shirt, accent) {
  const base = `<path d="M10 66 C10 49, 21 43, 32 43 C43 43, 54 49, 54 66 Z" fill="${shirt}" stroke="#10100F" stroke-width="3" stroke-linejoin="round"/>`;
  if (style === 'collar') {
    return `${base}
      <path d="M24 44 L32 54 L40 44" fill="#FFFFFF" stroke="#10100F" stroke-width="2.4" stroke-linejoin="round"/>
      <path d="M24 44 L20 49 L27 52 Z" fill="${accent}" stroke="#10100F" stroke-width="2"/>
      <path d="M40 44 L44 49 L37 52 Z" fill="${accent}" stroke="#10100F" stroke-width="2"/>`;
  }
  if (style === 'hoodie') {
    return `${base}
      <path d="M21 45 C23 53, 41 53, 43 45" fill="none" stroke="#10100F" stroke-width="2.4"/>
      <line x1="27" y1="51" x2="27" y2="60" stroke="#10100F" stroke-width="2.2" stroke-linecap="round"/>
      <line x1="37" y1="51" x2="37" y2="60" stroke="#10100F" stroke-width="2.2" stroke-linecap="round"/>
      <circle cx="27" cy="60" r="1.8" fill="${accent}" stroke="#10100F" stroke-width="1.2"/>
      <circle cx="37" cy="60" r="1.8" fill="${accent}" stroke="#10100F" stroke-width="1.2"/>`;
  }
  if (style === 'stripes') {
    return `${base}
      <line x1="13" y1="54" x2="51" y2="54" stroke="${accent}" stroke-width="4"/>
      <line x1="11" y1="61" x2="53" y2="61" stroke="#FFFFFF" stroke-width="3"/>`;
  }
  if (style === 'overalls') {
    return `${base}
      <path d="M22 46 L22 65 H42 V46" fill="${accent}" stroke="#10100F" stroke-width="2.4"/>
      <circle cx="25" cy="53" r="2.2" fill="#FFF367" stroke="#10100F" stroke-width="1.6"/>
      <circle cx="39" cy="53" r="2.2" fill="#FFF367" stroke="#10100F" stroke-width="1.6"/>`;
  }
  if (style === 'scarf') {
    return `${base}
      <path d="M18 44 Q32 52 46 44 L48 50 Q32 58 16 50 Z" fill="${accent}" stroke="#10100F" stroke-width="2.4" stroke-linejoin="round"/>
      <path d="M36 49 L41 64 L47 62 L42 48 Z" fill="${accent}" stroke="#10100F" stroke-width="2.2" stroke-linejoin="round"/>`;
  }
  return `${base}<path d="M25 45 Q32 50 39 45" fill="none" stroke="#10100F" stroke-width="2.2" stroke-linecap="round"/>`;
}

function renderBackHair(style, hair, accent) {
  if (style === 'hijab') {
    return `<path d="M13 38 C12 16, 20 8, 32 8 C44 8, 52 16, 51 38 C51 47, 45 51, 32 51 C19 51, 13 47, 13 38 Z" fill="${accent}" stroke="#10100F" stroke-width="3"/>`;
  }
  if (style === 'bob') {
    return `<path d="M15 35 C14 14, 21 9, 32 9 C43 9, 50 14, 49 35 L49 43 C46 45, 42 44, 41 40 H23 C22 44, 18 45, 15 43 Z" fill="${hair}" stroke="#10100F" stroke-width="3"/>`;
  }
  if (style === 'wavy') {
    return `<path d="M14 26 C13 12, 22 8, 32 8 C42 8, 51 12, 50 26 C53 31, 50 38, 52 44 C47 47, 41 46, 39 41 H25 C23 46, 17 47, 12 44 C14 38, 11 31, 14 26 Z" fill="${hair}" stroke="#10100F" stroke-width="3"/>`;
  }
  if (style === 'curly') {
    return `<g fill="${hair}" stroke="#10100F" stroke-width="2.6">
      <circle cx="20" cy="20" r="8"/><circle cx="32" cy="14" r="9"/><circle cx="44" cy="20" r="8"/>
      <circle cx="17" cy="30" r="6"/><circle cx="47" cy="30" r="6"/>
    </g>`;
  }
  if (style === 'buns') {
    return `<g fill="${hair}" stroke="#10100F" stroke-width="2.8">
      <circle cx="18" cy="15" r="7"/><circle cx="46" cy="15" r="7"/>
      <circle cx="32" cy="24" r="14"/>
    </g>`;
  }
  if (style === 'ponytail') {
    return `<g fill="${hair}" stroke="#10100F" stroke-width="2.8">
      <path d="M44 19 C54 19, 57 30, 52 40 C48 39, 46 34, 46 28 Z"/>
      <circle cx="44" cy="20" r="3" fill="${accent}"/>
      <circle cx="32" cy="24" r="14"/>
    </g>`;
  }
  return '';
}

function renderFrontHair(style, hair, accent) {
  if (style === 'hijab') {
    return `<path d="M20 26 C22 17, 42 17, 44 26" fill="none" stroke="#10100F" stroke-width="2.2"/>`;
  }
  if (style === 'cap') {
    return `<g>
      <path d="M18 25 C19 11, 45 11, 46 25 Z" fill="${accent}" stroke="#10100F" stroke-width="3"/>
      <circle cx="32" cy="12" r="2.2" fill="#FFF367" stroke="#10100F" stroke-width="1.8"/>
      <path d="M19 24 L51 22 C53 22, 53 26, 50 26 L18 27 Z" fill="#10100F" stroke="#10100F" stroke-width="1.5"/>
    </g>`;
  }
  if (style === 'beanie') {
    return `<g>
      <path d="M17 26 C17 11, 47 11, 47 26 Z" fill="${accent}" stroke="#10100F" stroke-width="3"/>
      <rect x="16" y="21" width="32" height="7" rx="3.5" fill="#FFFBF2" stroke="#10100F" stroke-width="2.6"/>
      <circle cx="32" cy="10" r="4" fill="${accent}" stroke="#10100F" stroke-width="2.4"/>
    </g>`;
  }
  if (style === 'spiky') {
    return `<path d="M19 26 L18 16 L24 19 L27 10 L33 17 L39 10 L42 18 L47 15 L45 26 C40 20, 24 20, 19 26 Z" fill="${hair}" stroke="#10100F" stroke-width="2.6" stroke-linejoin="round"/>`;
  }
  if (style === 'headband') {
    return `<g>
      <path d="M19 25 C20 14, 44 14, 45 25 Z" fill="${hair}" stroke="#10100F" stroke-width="2.6"/>
      <path d="M19 23 Q32 19 45 23" fill="none" stroke="${accent}" stroke-width="5" stroke-linecap="round"/>
      <path d="M19 23 Q32 19 45 23" fill="none" stroke="#10100F" stroke-width="1.4" stroke-linecap="round"/>
    </g>`;
  }
  if (style === 'fade') {
    return `<path d="M20 26 C20 15, 44 15, 44 26 L41 21 C36 18, 28 18, 23 21 Z" fill="${hair}" stroke="#10100F" stroke-width="2.4" stroke-linejoin="round"/>`;
  }
  if (style === 'sidepart') {
    return `<path d="M19 27 C19 13, 45 12, 45 26 C40 20, 34 21, 29 19 C24 23, 21 24, 19 27 Z" fill="${hair}" stroke="#10100F" stroke-width="2.6" stroke-linejoin="round"/>`;
  }
  return `<path d="M19 27 C20 16, 27 14, 32 14 C38 14, 44 17, 45 27 C40 22, 35 22, 30 24 C25 22, 22 24, 19 27 Z" fill="${hair}" stroke="#10100F" stroke-width="2.4" stroke-linejoin="round"/>`;
}

function renderEyes(style) {
  if (style === 'wink') {
    return `<circle cx="27.5" cy="30" r="2.2" fill="#10100F"/>
      <path d="M33.5 30.5 Q36.5 27.5 39.5 30.5" fill="none" stroke="#10100F" stroke-width="2.4" stroke-linecap="round"/>`;
  }
  if (style === 'sparkle') {
    return `<circle cx="27.5" cy="30" r="2.5" fill="#10100F"/><circle cx="28.3" cy="29.2" r="0.9" fill="#FFFFFF"/>
      <circle cx="36.5" cy="30" r="2.5" fill="#10100F"/><circle cx="37.3" cy="29.2" r="0.9" fill="#FFFFFF"/>`;
  }
  if (style === 'round_glasses') {
    return `<circle cx="27" cy="30" r="2" fill="#10100F"/><circle cx="37" cy="30" r="2" fill="#10100F"/>
      <circle cx="27" cy="30" r="4.6" fill="none" stroke="#10100F" stroke-width="2.2"/>
      <circle cx="37" cy="30" r="4.6" fill="none" stroke="#10100F" stroke-width="2.2"/>
      <line x1="31.6" y1="30" x2="32.4" y2="30" stroke="#10100F" stroke-width="2.2"/>`;
  }
  if (style === 'square_glasses') {
    return `<circle cx="27" cy="30" r="1.9" fill="#10100F"/><circle cx="37" cy="30" r="1.9" fill="#10100F"/>
      <rect x="22" y="26" width="9.2" height="7.6" rx="2" fill="none" stroke="#10100F" stroke-width="2.2"/>
      <rect x="32.8" y="26" width="9.2" height="7.6" rx="2" fill="none" stroke="#10100F" stroke-width="2.2"/>
      <line x1="31.2" y1="29.5" x2="32.8" y2="29.5" stroke="#10100F" stroke-width="2.2"/>`;
  }
  if (style === 'sunglasses') {
    return `<rect x="21.5" y="26" width="9.5" height="7.2" rx="3" fill="#10100F"/>
      <rect x="33" y="26" width="9.5" height="7.2" rx="3" fill="#10100F"/>
      <line x1="31" y1="28.5" x2="33" y2="28.5" stroke="#10100F" stroke-width="2.6"/>
      <line x1="23.5" y1="28.2" x2="26.5" y2="31" stroke="#FFFFFF" stroke-width="1.4" stroke-linecap="round" opacity="0.6"/>
      <line x1="35" y1="28.2" x2="38" y2="31" stroke="#FFFFFF" stroke-width="1.4" stroke-linecap="round" opacity="0.6"/>`;
  }
  return `<circle cx="27.5" cy="30" r="2.2" fill="#10100F"/><circle cx="36.5" cy="30" r="2.2" fill="#10100F"/>`;
}

function renderMouth(style) {
  if (style === 'grin') {
    return `<path d="M27 35 Q32 41 37 35 Z" fill="#FFFFFF" stroke="#10100F" stroke-width="2" stroke-linejoin="round"/>`;
  }
  if (style === 'cheer') {
    return `<path d="M28 35.5 Q32 40.5 36 35.5" fill="none" stroke="#10100F" stroke-width="2.4" stroke-linecap="round"/>`;
  }
  if (style === 'calm') {
    return `<path d="M29 36.5 Q32 38 35 36.5" fill="none" stroke="#10100F" stroke-width="2.2" stroke-linecap="round"/>`;
  }
  if (style === 'cat') {
    return `<path d="M28 36 Q30 38.5 32 36 Q34 38.5 36 36" fill="none" stroke="#10100F" stroke-width="2.1" stroke-linecap="round"/>`;
  }
  if (style === 'oh') {
    return `<circle cx="32" cy="36.8" r="2.2" fill="#FF8FA3" stroke="#10100F" stroke-width="1.8"/>`;
  }
  return `<path d="M27.5 36 Q32 39.8 36.5 36" fill="none" stroke="#10100F" stroke-width="2.3" stroke-linecap="round"/>`;
}

function renderHeadphones(accent) {
  return `<g>
    <path d="M17 29 C17 13, 47 13, 47 29" fill="none" stroke="#10100F" stroke-width="4" stroke-linecap="round"/>
    <path d="M17 29 C17 13, 47 13, 47 29" fill="none" stroke="${accent}" stroke-width="2" stroke-linecap="round"/>
    <rect x="14" y="25" width="6" height="11" rx="3" fill="${accent}" stroke="#10100F" stroke-width="2.2"/>
    <rect x="44" y="25" width="6" height="11" rx="3" fill="${accent}" stroke="#10100F" stroke-width="2.2"/>
  </g>`;
}

SLOTS.forEach((slot, i) => {
  const bg = BACKGROUNDS[(i * 3) % BACKGROUNDS.length];
  const pat = BG_PATTERNS[(i * 5) % BG_PATTERNS.length];
  const skin = SKIN_TONES[(i * 2 + Math.floor(i / 6)) % SKIN_TONES.length];
  const hair = HAIR_COLORS[(i * 3 + 1) % HAIR_COLORS.length];
  const shirt = SHIRT_COLORS[(i * 7 + 2) % SHIRT_COLORS.length];
  const accent = ACCENT_COLORS[(i * 5 + 3) % ACCENT_COLORS.length];
  const hairStyle = HAIR_STYLES[i % HAIR_STYLES.length];
  const outfit = OUTFIT_STYLES[(i * 2 + 1) % OUTFIT_STYLES.length];
  const eyes = EYE_STYLES[(i * 5 + 2) % EYE_STYLES.length];
  const mouth = MOUTH_STYLES[(i * 3 + 4) % MOUTH_STYLES.length];
  const hasHeadphones = i % 5 === 3 && hairStyle !== 'hijab' && hairStyle !== 'cap' && hairStyle !== 'beanie';
  const hasBlush = i % 2 === 0;
  const hasEarrings = i % 4 === 1 && hairStyle !== 'hijab';
  const hasFreckles = i % 7 === 4;

  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" width="64" height="64">
  <rect width="64" height="64" fill="${bg}"/>
  ${renderPattern(pat, i)}
  ${renderOutfit(outfit, shirt, accent)}
  <rect x="28" y="38" width="8" height="9" rx="3" fill="${skin}" stroke="#10100F" stroke-width="2.6"/>
  ${renderBackHair(hairStyle, hair, accent)}
  ${hairStyle !== 'hijab' ? `<circle cx="19" cy="31" r="3.2" fill="${skin}" stroke="#10100F" stroke-width="2.4"/><circle cx="45" cy="31" r="3.2" fill="${skin}" stroke="#10100F" stroke-width="2.4"/>` : ''}
  ${hasEarrings ? `<circle cx="19" cy="35" r="1.8" fill="#FFF367" stroke="#10100F" stroke-width="1.3"/><circle cx="45" cy="35" r="1.8" fill="#FFF367" stroke="#10100F" stroke-width="1.3"/>` : ''}
  <ellipse cx="32" cy="30" rx="12.5" ry="13.5" fill="${skin}" stroke="#10100F" stroke-width="3"/>
  ${renderFrontHair(hairStyle, hair, accent)}
  ${hasHeadphones ? renderHeadphones(accent) : ''}
  ${renderEyes(eyes)}
  ${hasBlush ? `<circle cx="24" cy="34.5" r="2.1" fill="#FF8FA3" opacity="0.65"/><circle cx="40" cy="34.5" r="2.1" fill="#FF8FA3" opacity="0.65"/>` : ''}
  ${hasFreckles ? `<g fill="#8B5E3C" opacity="0.6"><circle cx="23.5" cy="33" r="0.8"/><circle cx="25.5" cy="34" r="0.8"/><circle cx="38.5" cy="34" r="0.8"/><circle cx="40.5" cy="33" r="0.8"/></g>` : ''}
  ${renderMouth(mouth)}
</svg>
`;
  fs.writeFileSync(path.join(outDir, `avatar-${slot}.svg`), svg, 'utf8');
});

console.log(`Generated ${SLOTS.length} avatars in ${outDir}`);
