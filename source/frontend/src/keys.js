// Key bindings: turning a key press into the same "Ctrl+Alt+Shift+F2" form the backend uses
// (core/keys.go normKeys), and what the app already uses those keys for.

const NAMED = { Insert: "Insert", Delete: "Delete", Home: "Home", End: "End", PageUp: "PageUp", PageDown: "PageDown",
  ArrowUp: "Up", ArrowDown: "Down", ArrowLeft: "Left", ArrowRight: "Right", Space: "Space" };

// comboOf returns the bindable combination for a keydown, or "": a function key (alone or
// with modifiers), or another key with Ctrl or Alt. AltGr is typing (ą, €), not a shortcut.
export function comboOf(e) {
  if (e.getModifierState?.("AltGraph")) return "";
  const code = e.code || "";
  let key = "";
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(e.key)) key = e.key;
  else if (/^Key[A-Z]$/.test(code)) key = code.slice(3);
  else if (/^Digit[0-9]$/.test(code)) key = code.slice(5);
  else if (NAMED[code]) key = NAMED[code];
  if (!key) return "";
  const ctrl = e.ctrlKey || e.metaKey, alt = e.altKey;
  if (!/^F\d/.test(key) && !ctrl && !alt) return "";
  return (ctrl ? "Ctrl+" : "") + (alt ? "Alt+" : "") + (e.shiftKey ? "Shift+" : "") + key;
}

// Copy, paste, undo and friends can't be rebound: losing them in the message box would hurt.
export const RESERVED = new Set(["Ctrl+C", "Ctrl+V", "Ctrl+X", "Ctrl+A", "Ctrl+Z", "Ctrl+Y", "Ctrl+Shift+Z"]);

// What the app does with a combination out of the box (a binding on it takes over).
export const BUILTIN = {
  "Ctrl+K": "Switch channel", "Ctrl+F": "Find in chat", "Ctrl+Shift+F": "Search history", "Alt+Up": "Previous channel",
  "Alt+Down": "Next channel", "Alt+A": "Next channel with activity", "Ctrl+B": "Bold", "Ctrl+U": "Underline", "Ctrl+I": "Italic",
  "Ctrl+E": "Emoji", "F6": "Move between split panes", "F11": "Full screen",
};

// While Settings is recording a combination, the app's own key handling stays out of the way.
let recording = false;
export const setRecording = (on) => { recording = on; };
export const isRecording = () => recording;
