package core

import (
	"strings"
	"testing"
)

// The ends of replies, as agents write them. The first group becomes buttons,
// * is the recommended one; the second must not.
func TestReplyOptions(t *testing.T) {
	for _, c := range []struct{ reply, want string }{
		{"Both tests pass.\n\nWhat should I do next?\n\n1. **Release now** (recommended): tag it and push\n2. **Wait for the review**\n3. Something else", "*1. Release now|2. Wait for the review|3. Something else"},
		{"The options are:\n\n1. Keep the column\n2. Drop the column\n\nI recommend option 1. Which one do you prefer?", "*1. Keep the column|2. Drop the column"},
		{"Two ways:\n\nA) Move `status` first\nB) Fill the rows first\n\nWhich way?\n\nMy recommendation: B, since it can be undone.", "A. Move status first|*B. Fill the rows first"},
		{"**Option A: Rebase** on main\n**Option B: Merge** main\n\nWhich option would you like?", "Option A: Rebase on main|Option B: Merge main"},
		{"If you want, I can:\n- add a test\n- update the [guide](https://example.com/a)", "add a test|update the guide"},
		{"It is ready. Would you like me to:\n1. Open the page — it takes a minute\n2. Stop here", "1. Open the page|2. Stop here"},
		{"Pick one:\n\n1. **Small fix**\n   Only the date.\n   - one file\n   - no new test\n\n2. **Full fix** — recommended\n   The date and the time zone.\n", "1. Small fix|*2. Full fix"},
		{"1. Now\r\n2. Tonight\r\n\r\nReply with a number.", "1. Now|2. Tonight"},
		{"## How would you like to go on?\n\n1. **Ship it (Recommended)**\n2. **Hold it**", "*1. Ship it|2. Hold it"},
		{"Do you want me to do any of these?\n\n- Clean up the old rows\n- Write the note", "Clean up the old rows|Write the note"},
		{"I'd go with 2. Which should I take?\n1. Left\n2. Right", "1. Left|*2. Right"},
		{"Which should I take?\n1. Left (recommended)\n2. Right (recommended)", "1. Left|2. Right"},
		{"\u6d4b\u8bd5\u90fd\u901a\u8fc7\u4e86\u3002\n\n\u63a5\u4e0b\u6765\u4f60\u60f3\u505a\u4ec0\u4e48\uff1f\n\n1. **\u73b0\u5728\u53d1\u5e03**\uff08\u63a8\u8350\uff09\uff1a\u6253\u6807\u7b7e\n2. **\u5148\u7b49\u5ba1\u67e5**\n3. \u90fd\u4e0d\u505a", "*1. \u73b0\u5728\u53d1\u5e03|2. \u5148\u7b49\u5ba1\u67e5|3. \u90fd\u4e0d\u505a"},
		{"\u65b9\u6848\u4e00\uff1a\u5148\u8fc1\u79fb\n\u65b9\u6848\u4e8c\uff1a\u5148\u8865\u6570\u636e\n\n\u6211\u5efa\u8bae\u65b9\u6848\u4e8c\u3002\u4f60\u9009\u54ea\u4e2a\uff1f", "\u65b9\u6848\u4e00: \u5148\u8fc1\u79fb|*\u65b9\u6848\u4e8c: \u5148\u8865\u6570\u636e"},
		{"\u8bf7\u9009\u62e9\uff1a\n1\u3001\u4fdd\u7559\u8fd9\u4e00\u5217\n2\u3001\u4e0d\u8981\u8fd9\u4e00\u5217", "1. \u4fdd\u7559\u8fd9\u4e00\u5217|2. \u4e0d\u8981\u8fd9\u4e00\u5217"},
		{"\u9700\u8981\u6211\uff1a\n- \u52a0\u4e00\u4e2a\u6d4b\u8bd5\n- \u66f4\u65b0\u8bf4\u660e", "\u52a0\u4e00\u4e2a\u6d4b\u8bd5|\u66f4\u65b0\u8bf4\u660e"},
		{"A. \u7528\u65e7\u63a5\u53e3\nB. \u7528\u65b0\u63a5\u53e3\n\n\u8981\u6211\u505a\u54ea\u4e00\u4e2a\uff1f\u63a8\u8350 B\u3002", "A. \u7528\u65e7\u63a5\u53e3|*B. \u7528\u65b0\u63a5\u53e3"},

		// a question, and one item that is marked
		{"Both tests pass. Shall I push it, release it as v1.4.0 and update both machines?\n\n1. Release now (recommended)\n2. Not now", "*1. Release now|2. Not now"},
		{"1. **Release now (recommended)**\n2. **Not now**\n\nShall I push it and update both machines?", "*1. Release now|2. Not now"},
		{"\u8981\u6211\u63a8\u9001\u3001\u53d1\u5e03 v1.4.0 \u5e76\u66f4\u65b0\u4e24\u53f0\u673a\u5668\u5417\uff1f\n1. **\u73b0\u5728\u53d1\u5e03\uff08\u63a8\u8350\uff09**\n2. **\u5148\u4e0d\u53d1**", "*1. \u73b0\u5728\u53d1\u5e03|2. \u5148\u4e0d\u53d1"},
		{"Three titles:\n\n1. **(Recommended)** \"Bills in one place\"\n2. \"All your bills\"\n\nThe first one names what a reader gets. Which one should I use?", "*1. \"Bills in one place\"|2. \"All your bills\""},
		{"The old rows are still there. Two ways to get rid of them:\n- **Now:** it locks the table\n- **Tonight:** nobody uses it then\n\nWhich do you prefer?", "Now|Tonight"},
		{"The table is locked. How should I handle the old rows?\n- **Move them** to a file\n- **Leave them** for now", "Move them to a file|Leave them for now"},
		{"\u63a5\u4e0b\u6765\u6211\u53ef\u4ee5\uff1a\n- **A**\uff1a\u8865\u6570\u636e\n- **B**\uff1a\u5148\u7b49\u5ba1\u67e5\n\n\u9009\u54ea\u4e2a\uff1f", "A. \u8865\u6570\u636e|B. \u5148\u7b49\u5ba1\u67e5"},

		// what a reader does not see is not in it, and HTML stays text
		{"Which one?\n1. Re\u200blease \u202enow\x1b[31m\n2. <b>Wait</b>\U000e0041", "1. Release now[31m|2. <b>Wait</b>"},
		{"Which one?\n1. " + strings.Repeat("long ", 50) + "\n2. Short", "1. " + strings.TrimSpace(strings.Repeat("long ", 32)[:159]) + "…|2. Short"},

		{"What I did:\n1. Added the column\n2. Filled the rows\n3. Ran the test", ""},
		{"The plan:\n\n1. Add the column\n2. Fill the rows\n3. Run the test\n\nShall I go ahead?", ""},
		{"Do you want me to go ahead with this plan?\n\n1. Add the column\n2. Fill the rows", ""},
		{"Next steps:\n- Deploy\n- Watch the log", ""},
		{"Which files changed?\n- a.go\n- b.go", ""},
		{"Here is how to run it:\n1. Open the page\n2. Press Start\n\nLet me know how it goes.", ""},
		{"Tell me what you see:\n1. Run the first command\n2. Run the second command", ""},
		{"What you want to watch for:\n- slow pages\n- lost rows", ""},
		{"What I found:\n- The cart is slow\n- The docs are old\n\nI can fix the cart, or write the docs first. Which do you want?", ""},
		{"What I found:\n- The cart is slow\n- The docs are old\n\nWhich do you want?", ""},
		{"The new key:\n- **Name:** billing-demo\n- **Made:** today\n\nNothing uses it yet. Tell me which service should use it and I'll connect it.", ""},
		{"The new key:\n1. Name: billing-demo\n2. Made: today\n\nTell me which service should use it.", ""},
		{"What I would do, in order:\n1. Lock the table\n2. Move the rows\n3. Open it again\n\nWhich should I start with?", ""},
		{"What I would do, in order:\n1. Lock the table\n2. Move the rows\n\nI can do the first one now. Which one do you want?", ""},
		{"Done today:\n1. The cart\n2. The docs\n\nWhat would you like to do next?", ""},
		{"Three tabs are open:\n1. The shop\n2. The mail\n\nTell me which app you mean.", ""},
		{"Shall I go ahead?\n1. Lock the table\n2. Move the rows", ""},
		{"Shall I add both?\n1. A test (recommended)\n2. A note (recommended)", ""},
		{"Two steps are left:\n1. Lock the table (recommended)\n2. Move the rows\n\nThe docs are done too. Shall I send the note to Ana?", ""},
		{"May I read the other machine for an hour?\n1. Allow (recommended): reply grant abcde\n2. Decline: reply grant no", ""},
		{"\u6211\u67e5\u5230\uff1a\n- \u8d2d\u7269\u8f66\u6162\n- \u6587\u6863\u65e7\n\n\u6211\u53ef\u4ee5\u5148\u4fee\u8d2d\u7269\u8f66\uff0c\u4e5f\u53ef\u4ee5\u5148\u5199\u6587\u6863\u3002\u4f60\u60f3\u8981\u54ea\u4e2a\uff1f", ""},
		{"\u6309\u987a\u5e8f\uff1a\n1. \u9501\u8868\n2. \u642c\u6570\u636e\n3. \u89e3\u9501\n\n\u7b2c 1 \u6b65\u6211\u73b0\u5728\u5c31\u80fd\u505a\u3002\u8981\u5148\u505a\u54ea\u4e2a\uff1f", ""},
		{"\u6309\u987a\u5e8f\uff1a\n1. \u9501\u8868\n2. \u642c\u6570\u636e\n\n\u8981\u5148\u505a\u54ea\u4e2a\uff1f", ""},
		{"\u65b0\u7684 key\uff1a\n- \u540d\u5b57\uff1abilling-demo\n- \u65e5\u671f\uff1a\u4eca\u5929\n\n\u544a\u8bc9\u6211\u54ea\u4e2a\u670d\u52a1\u8981\u7528\u5b83\uff0c\u6211\u6765\u63a5\u4e0a\u3002", ""},
		{"\u8bf7\u518d\u8bd5\u4e00\u6b21\uff0c\u770b\u4e24\u4ef6\u4e8b\uff1a\n- \u5b57\u4f1a\u4e0d\u4f1a\u6d88\u5931\n- \u4f1a\u4e0d\u4f1a\u91cd\u53e0\n\n\u5982\u679c\u8fd8\u662f\u4e0d\u884c\uff0c\u544a\u8bc9\u6211\u662f\u54ea\u79cd\uff0c\u6211\u518d\u6539\u3002", ""},
		{"Before I start, which should I use?\n1. Which region?\n2. Which date?", ""},
		{"The options I looked at:\n1. One table\n2. Two tables\n\nI took the first one.", ""},
		{"Which should I do?\n1. Release\n2. Wait\n\nMeanwhile the build is green.", ""},
		{"Which should I do? This is what I found:\n1. A slow query\n2. A lost row", ""},
		{"1. Add the column\n2. Fill the rows\n3. Run the test\n\nWhich of these should I skip?", ""},
		{"Two of them failed:\n- cart\n- docs\n\nDo you know which one is new?", ""},
		{"Which one?\n1. Only one", ""},
		{"Which one?\n1. a\n2. b\n3. c\n4. d\n5. e\n6. f", ""},
		{"Which one?\n2. b\n3. c", ""},
		{"Which one?\n- /clear\n- !rm", ""},
		{"Which one?\n```\n1. a\n2. b\n```", ""},
		{"Which one?\n```\n1. a\n2. b", ""},
		{"> Which one?\n> 1. a\n> 2. b", ""},
		{"| Which one? |\n|---|\n| 1. a |\n| 2. b |", ""},
		{"Which one?\nIt used:\n1.5 GB\n2.5 GB", ""},
		{"\u6211\u505a\u4e86\uff1a\n1. \u52a0\u4e86\u4e00\u5217\n2. \u8865\u4e86\u6570\u636e\n3. \u8dd1\u4e86\u6d4b\u8bd5", ""},
		{"\u8ba1\u5212\uff1a\n1. \u52a0\u4e00\u5217\n2. \u8865\u6570\u636e\n3. \u8dd1\u6d4b\u8bd5\n\n\u8981\u6211\u7ee7\u7eed\u5417\uff1f", ""},
		{"\u63a5\u4e0b\u6765\u8981\u505a\u4ec0\u4e48\uff1a\n1. \u90e8\u7f72\n2. \u770b\u65e5\u5fd7", ""},
		{"\u6539\u4e86\u54ea\u4e9b\u6587\u4ef6\uff1f\n- a.go\n- b.go", ""},
		{"\u8bf7\u9009\u62e9\u8bbe\u7f6e\uff0c\u7136\u540e\uff1a\n1. \u6253\u5f00\u9875\u9762\n2. \u70b9\u5f00\u59cb", ""},
		{"1. \u52a0\u4e00\u5217\n2. \u8865\u6570\u636e\n\n\u4f60\u8981\u8df3\u8fc7\u54ea\u4e00\u6b65\uff1f", ""},
		{"\u4e0b\u4e00\u6b65\uff1a\n1. \u90e8\u7f72\n2. \u770b\u65e5\u5fd7", ""},
		{"No list. Which one?", ""},
		{"", ""},
	} {
		var got []string
		for _, o := range OptionsOf([]ChatTurn{{Role: "user", Text: "x"}, {Role: "assistant", Text: c.reply}}) {
			if o.Recommended {
				o.Text = "*" + o.Text
			}
			got = append(got, o.Text)
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%s\n  got  %q\n  want %q", c.reply, g, c.want)
		}
	}
	if o := OptionsOf([]ChatTurn{{Role: "assistant", Text: "Which one?\n1. a\n2. b"}, {Role: "user", Text: "1"}}); o != nil {
		t.Errorf("the user has answered: %v", o)
	}
}
