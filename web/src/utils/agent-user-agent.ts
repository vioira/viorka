// Mirror protocol/v1.ValidPanelUserAgent. Never interpolate raw header text
// into the two-shell installer, including inside quoted strings.
export function encodeAgentHeader(value: string) {
  if (!value || value.length > 192 || value.trim() !== value || /[^ -~]|["\\]/.test(value)) {
    throw new Error(
      'User-Agent 需为 1 到 192 个可打印 ASCII 字符，不能包含双引号、反斜杠或首尾空格。',
    );
  }
  return Array.from(value, (ch) => ch.charCodeAt(0).toString(16).padStart(2, '0')).join('');
}

export function generateAgentHeader() {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  return `ViorkaAgent/${Array.from(bytes, (n) => n.toString(16).padStart(2, '0')).join('')}`;
}
