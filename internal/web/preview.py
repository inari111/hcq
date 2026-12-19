"""python3 internal/web/preview.py > /tmp/hcq-preview.html"""
from pathlib import Path

root = Path(__file__).parent
assets = root / 'static'
page = (assets / 'index.html').read_text()
css = (assets / 'app.css').read_text()
app = (assets / 'app.js').read_text()
mock = (root / 'preview.js').read_text()
print(page.replace('<link rel="stylesheet" href="/app.css">', f'<style>{css}</style>')
      .replace('<script src="/app.js"></script>', f'<script>{mock}</script><script>{app}</script>'))
