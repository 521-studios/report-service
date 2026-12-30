// A picture is { blob, width, height }, always drawn by us.

const MAX_BYTES = 5 * 1024 * 1024 // the service's upload form refuses more
const MAX_SIDE = 3000 // of a picture from the device; iPhones can't draw a canvas over 16 million pixels

const toBlob = (canvas, type, quality) => new Promise((resolve) => canvas.toBlob(resolve, type, quality))

export async function fromCanvas(canvas, type = 'image/png') {
  let blob = type === 'image/png' ? await toBlob(canvas, type) : null
  for (const quality of [0.9, 0.75, 0.5]) {
    if (blob && blob.size <= MAX_BYTES) break
    blob = await toBlob(canvas, 'image/jpeg', quality)
  }
  if (!blob || blob.size > MAX_BYTES) throw new Error('The browser gave no image that fits')
  return { blob, width: canvas.width, height: canvas.height }
}

async function draw(blob, maxSide, paint) {
  const image = await createImageBitmap(blob)
  try {
    const scale = Math.min(1, maxSide / Math.max(image.width, image.height))
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(image.width * scale))
    canvas.height = Math.max(1, Math.round(image.height * scale))
    const ink = canvas.getContext('2d')
    ink.fillStyle = '#fff' // under anything see-through, which JPEG would turn black
    ink.fillRect(0, 0, canvas.width, canvas.height)
    ink.drawImage(image, 0, 0, canvas.width, canvas.height)
    paint?.(ink)
    return await fromCanvas(canvas, blob.type)
  } finally {
    image.close()
  }
}

// A file from the device, redrawn, so the place and camera a phone stores in a
// photo aren't sent. Throws when it isn't a picture the browser can read.
export const fromFile = (file) => draw(file, MAX_SIDE)

// The picture with its covered parts gone: they are painted over before the
// file is made, out to whole pixels, so no edge shows through.
export async function burnIn(picture, covers) {
  if (!covers.length) return picture
  return draw(picture.blob, Infinity, (ink) => {
    ink.fillStyle = '#000'
    for (const { x, y, w, h } of covers) {
      const left = Math.floor(x), top = Math.floor(y)
      ink.fillRect(left, top, Math.ceil(x + w) - left, Math.ceil(y + h) - top)
    }
  })
}
