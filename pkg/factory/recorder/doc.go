// Package recorder drives a web app through scripted steps in a real
// browser and records acceptance evidence: one captioned screenshot per
// acceptance criterion, the walkthrough as a screencast of JPEG frames with
// an index, console messages and uncaught exceptions, network traffic as a
// HAR 1.2-shaped JSON file, and a summary.
//
// It drives Chrome with chromedp (the Chrome DevTools Protocol, pure Go). A
// plan is a list of steps (navigate, click, fill, wait, assert_text,
// screenshot) read from JSON, YAML (ParsePlan) or a line format
// (ParseScript):
//
//	plan, _ := recorder.ParseScript(`
//	base http://127.0.0.1:3000
//	criterion A-001 "Given a user, when they sign in, then the dashboard greets them"
//	navigate /login
//	fill #email ada@example.com
//	click "button[type=submit]"
//	assert_text h1 "Welcome, Ada" @A-001
//	`)
//	summary, err := recorder.Run(ctx, plan, recorder.Options{OutDir: "evidence"})
//
// The screencast is saved as frames plus screencast/index.json; it is not
// encoded to MP4 (run ffmpeg over the frames when a video file is needed).
// Header values that carry credentials (Authorization, Cookie, Set-Cookie,
// X-Api-Key, ...) are redacted in the HAR file, because evidence is shown
// to people.
//
// The Assembler is the pure part: it turns browser events into the evidence
// directory and can be driven without a browser.
package recorder
