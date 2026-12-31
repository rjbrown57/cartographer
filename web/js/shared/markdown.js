import createDOMPurify from 'dompurify';
import { marked } from 'marked';
const purifier = typeof window === 'undefined' ? undefined : createDOMPurify(window);
export function RenderMarkdown(markdown) {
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
function EscapeHTML(value) {
    return value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
