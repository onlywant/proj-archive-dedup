const fs = require("fs");
const path = require("path");
const { app, nativeImage } = require("electron");

async function main() {
  const root = path.resolve(__dirname, "..");
  const iconDir = path.join(root, "desktop", "icons");
  const svgPath = path.join(iconDir, "app-icon.svg");
  const pngPath = path.join(iconDir, "app-icon-1024.png");

  const svgText = fs.readFileSync(svgPath, "utf-8");
  const dataUrl = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svgText)}`;
  const img = nativeImage.createFromDataURL(dataUrl);
  if (img.isEmpty()) {
    throw new Error(`无法加载 SVG: ${svgPath}`);
  }
  const resized = img.resize({ width: 1024, height: 1024, quality: "best" });
  fs.writeFileSync(pngPath, resized.toPNG());
}

app.whenReady().then(async () => {
  try {
    await main();
    app.exit(0);
  } catch (err) {
    console.error(String(err?.stack || err));
    app.exit(1);
  }
});
