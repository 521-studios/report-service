// A stranger's text with its invisible and reordering characters written out, as
// [U+202E]: an admin has to see everything that whoever reads the report next
// will. The two that make up emoji stay, inside emoji. (No lookbehind: Safari's
// misses some of these.)
const PICTURE = String.raw`\p{Extended_Pictographic}\uFE0F?\p{Emoji_Modifier}?`
const KEEP = String.raw`[\n\t]|${PICTURE}(?:\u200D${PICTURE})*|\p{Emoji}\uFE0F`
const HIDDEN = new RegExp(String.raw`(${KEEP})|[\p{C}\p{Default_Ignorable_Code_Point}\p{Zl}\p{Zp}\u2800]`, 'gu')

const code = (c) => `[U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}]`

// Marks after the sixth on one letter are written out too: a tall stack is cut
// off at its line. Real words need a few (Burmese has four).
export const visible = (text) => String(text)
  .replace(HIDDEN, (c, keep) => keep ?? code(c))
  .replace(/(\p{M}{6})(\p{M}+)/gu, (_, some, rest) => some + [...rest].map(code).join(''))
