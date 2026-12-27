package webassets

import "embed"

//go:embed *.html *.css *.js *.png *.svg *.ico *.webmanifest images/integrations/*.svg pierre/*.js.gz katex/*.js katex/*.css katex/*.woff2 inter/*.woff2 inter/LICENSE
var FS embed.FS
