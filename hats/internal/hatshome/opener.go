package hatshome

import "html"

func openerHTML(address string) string {
	a := html.EscapeString(address)
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url=` + a + `">
<title>blackbird hats</title>
</head>
<body>
<p><a href="` + a + `">Open the hats page</a></p>
</body>
</html>
`
}
