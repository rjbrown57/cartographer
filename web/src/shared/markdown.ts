import createDOMPurify from 'dompurify';
import { marked } from 'marked';

// Use one self-hosted sanitizer for all note and template rendering. Restrict
// note markup to HTML so raw SVG/MathML and styling cannot cross the UI boundary.
const purifier = typeof window === 'undefined' ? undefined : createDOMPurify(window);

// RenderMarkdown converts untrusted note markdown into sanitized HTML.
export function RenderMarkdown(markdown: string): string {
    if (!purifier?.isSupported) {
        return EscapeHTML(markdown).replace(/\n/g, '<br>');
    }

    const rendered = marked.parse(markdown || '', { async: false });
    if (typeof rendered !== 'string') {
        return EscapeHTML(markdown).replace(/\n/g, '<br>');
    }

    return purifier.sanitize(rendered, {
        USE_PROFILES: { html: true },
        FORBID_TAGS: ['form', 'style', 'iframe', 'object', 'embed'],
        FORBID_ATTR: ['style', 'srcdoc'],
    });
}

// EscapeHTML protects the plain-text markdown fallback.
function EscapeHTML(value: string): string {
    return value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
