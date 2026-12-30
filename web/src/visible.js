// A stranger's text with its invisible and reordering characters written out, as
// [U+202E]: an admin has to see everything that whoever reads the report next
// will. The two that join emoji stay, where they do join emoji.
const KEEP = String.raw`[\n\t]|(?<=\p{Emoji})\uFE0F|(?<=\p{Extended_Pictographic}[\uFE0F\p{Emoji_Modifier}]?)\u200D(?=\p{Extended_Pictographic})`
const HIDDEN = new RegExp(String.raw`(${KEEP})|[\p{C}\p{Default_Ignorable_Code_Point}\p{Zl}\p{Zp}\u2800]`, 'gu')

export const visible = (text) => String(text).replace(HIDDEN, (c, keep) => keep ?? `[U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}]`)
