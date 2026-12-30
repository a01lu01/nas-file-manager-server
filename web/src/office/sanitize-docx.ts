const HTML = 'http://www.w3.org/1999/xhtml';
const SVG = 'http://www.w3.org/2000/svg';
const MATH = 'http://www.w3.org/1998/Math/MathML';
const tags = new Map([
  [HTML, new Set('a article b blockquote br caption code col colgroup dd del div dl dt em figcaption figure footer h1 h2 h3 h4 h5 h6 header hr i img ins li mark ol p pre q s section small span strong style sub sup table tbody td tfoot th thead tr u ul wbr'.split(' '))],
  [SVG, new Set('circle clipPath defs ellipse g image line linearGradient mask path polygon polyline radialGradient rect stop svg text tspan'.split(' '))],
  [MATH, new Set('math maction menclose mfrac mi mmultiscripts mn mo mover mpadded mphantom mprescripts mroot mrow ms mspace msqrt mstyle msub msubsup msup mtable mtd mtext mtr munder munderover'.split(' '))],
]);
const attributes = new Set('alt class colspan dir height id lang role rowspan scope span title width'.split(' '));
const svgAttributes = new Set('alignment-baseline cx cy d dominant-baseline dx dy fill fill-opacity fill-rule gradientTransform gradientUnits opacity points preserveAspectRatio r rx ry stop-color stop-opacity stroke stroke-dasharray stroke-linecap stroke-linejoin stroke-opacity stroke-width text-anchor transform viewBox x x1 x2 y y1 y2'.split(' '));
const mathAttributes = new Set('accent accentunder columnalign columnlines columnspacing display displaystyle fence lspace mathvariant maxsize minsize movablelimits rowalign rowlines rowspacing rspace scriptlevel separator stretchy'.split(' '));
const localImage = /^data:image\/(?:avif|bmp|gif|jpe?g|png|svg\+xml|tiff?|webp|x-icon);base64,[a-z0-9+/=\s]+$/i;
const localFont = /^data:(?:font\/(?:otf|ttf|woff2?)|application\/(?:octet-stream|x-font-ttf|font-woff));base64,[a-z0-9+/=\s]+$/i;
const cssFunctions = new Set('attr calc clamp counter counters cubic-bezier fit-content format hsl hsla linear-gradient local max min radial-gradient repeat rgb rgba rotate rotateX rotateY scale scaleX scaleY steps translate translateX translateY var'.toLowerCase().split(' '));

function safeCss(text: string): boolean {
  const decoded = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(
    /\\(?:([a-f\d]{1,6})\s?|(\r\n|[\s\S]))/gi,
    (_, hex: string | undefined, escaped: string | undefined) => {
      if (!hex) return escaped?.replace(/[\r\n\f]/g, '') ?? '';
      const code = Number.parseInt(hex, 16);
      return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : '\ufffd';
    },
  );
  if (/@(?!font-face\b|counter-style\b|page\b)[a-z_-]/i.test(decoded)) return false;
  const withoutLocalUrls = decoded.replace(
    /\burl\s*\(\s*(?:"([^"]*)"|'([^']*)'|([^\s)]+))\s*\)/gi,
    (whole, double: string | undefined, single: string | undefined, unquoted: string | undefined) => {
      const url = double ?? single ?? unquoted ?? '';
      return localImage.test(url) || localFont.test(url) || /^#[\w-]+$/.test(url) ? 'none' : whole;
    },
  );
  return Array.from(withoutLocalUrls.matchAll(/([-a-z_][-\w]*)\s*\(/gi))
    .every(match => cssFunctions.has(match[1].toLowerCase()));
}

export function docxLink(value: string): string | undefined {
  const url = value.trim();
  if (url.startsWith('#')) return url;
  if (!/^(?:https?:\/\/|mailto:)/i.test(url)) return;
  try {
    const target = new URL(url);
    if (target.username || target.password) return;
    return target.href;
  } catch {
    return;
  }
}

/** Clean the detached renderer tree before any of its nodes enter the preview. */
export function sanitizeDocx(staging: HTMLElement, styles: HTMLElement) {
  const links = new WeakMap<Element, string>();
  for (const container of [staging, styles]) {
    for (const element of container.querySelectorAll('*')) {
      const ns = element.namespaceURI ?? '';
      const tag = element.localName;
      if (!tags.get(ns)?.has(tag) ||
          (tag === 'style' && !safeCss(element.textContent ?? ''))) {
        element.remove();
        continue;
      }
      if (ns === HTML && tag === 'a') {
        const link = docxLink(element.getAttribute('href') ?? '');
        if (link) links.set(element, link);
      }
      for (const attribute of Array.from(element.attributes)) {
        const { name, value } = attribute;
        const ordinary = attributes.has(name) || /^aria-[a-z-]+$/.test(name);
        const style = name === 'style' && safeCss(value);
        const image = (ns === HTML && tag === 'img' && name === 'src' ||
          ns === SVG && tag === 'image' && (name === 'href' || name === 'xlink:href')) && localImage.test(value);
        const svg = ns === SVG && svgAttributes.has(name) && safeCss(value);
        const math = ns === MATH && mathAttributes.has(name);
        if (!ordinary && !style && !image && !svg && !math) element.removeAttributeNode(attribute);
      }
      if (links.has(element)) {
        element.setAttribute('role', 'link');
        element.setAttribute('tabindex', '0');
      }
    }
  }
  return links;
}
