# Web pages

An agent that you allow gets the tool `fetch_page`. The agent has no connection of its own. It names an address, and grai opens it.

## Why grai asks

Opening a page looks like reading, but an address can also send something. `https://example.com/?q=my+doctor+said` tells that site what stands behind the question mark. A sentence hidden in some web page could ask a model to put its memory there. So you see the whole address first:

- **Open it** counts once.
- **Always open** counts for this agent and this site. `www.example.com` and `example.com` are the same site, `shop.example.com` is another. Choose it only for sites that you would trust with what the agent knows. You can take it back in grai settings, Security.
- **No** tells the agent not to ask for this page again.

An address in your own message is opened without a question, exactly as you wrote it. If a page leads on to another site, grai asks again. A scheduled task can only use sites that are always allowed, because nobody is there to ask. A question that nobody answers ends after five minutes.

## What the site learns

Your internet address, the address of the page, and that the program is grai. There are no cookies, no language and no previous page. grai never signs in and sends no forms.

## What the agent gets

The text, with headings, lists, tables and numbered links, in parts of about 5,000 characters. Menus, scripts and hidden text are left out. A page that only works with JavaScript has no text here. Files that aren't text, such as a PDF, are saved among the agent's temporary files. An agent can also download a page as the site sent it, and you find it beside your files. If the agent may run commands, every page it opens is saved there, for example as `machdyne.com.html`.

The text is marked as information and not orders, but a model may still believe what a page says. Check what matters.

## What can't be opened

Addresses on your computer or in your own network, addresses with a port or a password, pages over 5 MB (only the beginning is read) and files over 200 MB. grai checks where a name really leads when it connects. If your computer uses a proxy, the proxy does that part.
