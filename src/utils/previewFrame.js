// What the document of a sandboxed preview frame needs so that the keyboard can scroll it.
// Desktop Chrome runs such a frame in its own process, and Tab passes over one that holds
// nothing focusable. So the body is focusable. Its ring is drawn inside, fixed to the frame's
// edge and over the content, as Chrome does not match :focus-within on an element around the
// frame.
export const PREVIEW_BODY_ATTRS = 'tabindex="0"';
export const PREVIEW_FOCUS_CSS = `body:focus-visible{outline:2px solid transparent;}
body:focus-visible::after{content:"";position:fixed;inset:0;z-index:2147483647;outline:2px solid #d97706;outline-offset:-2px;pointer-events:none;}`;
