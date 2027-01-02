// Safari 标签页的状态栏只能指定纯色。复用已加载的封面，取顶端一小条的平均色，
// 再叠加与封面相近的深色遮罩，让白色的时钟、电量图标在亮图上也清晰。
export function sampleCoverTint(image: HTMLImageElement): string | undefined {
  if (!image.naturalWidth || !image.naturalHeight) return
  try {
    if (new URL(image.currentSrc || image.src).origin !== location.origin) return
    const canvas = document.createElement('canvas')
    canvas.width = 16
    canvas.height = 2
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.drawImage(image, 0, 0, image.naturalWidth, image.naturalHeight / 8, 0, 0, canvas.width, canvas.height)
    const { data } = ctx.getImageData(0, 0, canvas.width, canvas.height)
    const rgb = [0, 0, 0]
    for (let i = 0; i < data.length; i += 4) {
      rgb[0] += data[i]
      rgb[1] += data[i + 1]
      rgb[2] += data[i + 2]
    }
    const pixels = canvas.width * canvas.height
    const shaded = rgb.map((sum, i) => Math.round((sum / pixels + [2, 6, 23][i]) / 2))
    return `rgb(${shaded.join(', ')})`
  } catch {
    // 图片重定向到其他域名或浏览器限制画布读取时，沿用导航栏底色。
    return
  }
}
