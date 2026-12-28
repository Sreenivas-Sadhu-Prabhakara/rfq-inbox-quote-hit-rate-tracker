# RFQ inbox and quote hit-rate tracker

One place for a job shop's enquiries: a form customers fill in with a drawing and quantity, a costing
sheet to price each one, and a record of what became of every quote. Part of
[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), free tools for small businesses in
India and the Philippines.

## What it does

- **Customer form.** Part, quantity, up to 5 drawings (25 MB together), material, date needed and contact
  details. The customer gets a reference number only after everything is saved on the shop's disk.
- **Enquiries from elsewhere.** The shop types in what comes by WhatsApp, email, phone or at the counter.
- **Costing.** Material, machine setup and running time, outside work, rejection, overhead and profit, from
  the shop's own rates. Each saved quote keeps the rates it was made with and is never edited. A new price is
  a new quote on the same enquiry.
- **Quote message.** Written for WhatsApp or email. The shop sends it and then marks the quote as sent.
- **Hit rate.** By customer and by price band (the total of the quote), for any period, with a CSV of every quote.

## Who it's for

Machining, fabrication and other job shops whose enquiries arrive scattered across WhatsApp, email and
phone.

## Rules it implements

No law governs this work, so there is no regulation to cite. These are the rules the tool applies:

| Rule | Where it comes from | Checked |
|---|---|---|
| Hit rate = won ÷ (won + lost + closed with no answer). Each enquiry counts once. | This tool's own definition. Shops and books differ, so do not compare it with a rate counted another way. | no source |
| Fewer than 10 results is marked "too few to rely on" | This tool's own choice | no source |
| Material, outside work and running time are paid for on the rejected pieces too: good pieces ÷ (1 − rejection %). Setup is paid once. | Ordinary job costing, written out in `internal/rfq/cost.go` | no source |
| Profit % is added on cost. The share of the price is shown beside it. | Ordinary markup and margin arithmetic | no source |
| `https://wa.me/<number>` takes the full number in international format, without zeroes, brackets or dashes | [WhatsApp Help Center](https://faq.whatsapp.com/5913398998672934/?locale=en_US) | 22 December 2026, re-read 28 December 2026 |
| Philippine mobile numbers: +63, then ten digits starting with 9, without the leading 0. The page notes some newer VoIP codes start with 8: for those the tool opens WhatsApp without a number and the shop picks the contact | [Wikipedia](https://en.wikipedia.org/wiki/Telephone_numbers_in_the_Philippines), not an official source | 22 December 2026, re-read 28 December 2026 |
| Indian numbers: +91, then ten digits, without the leading 0 | [Wikipedia](https://en.wikipedia.org/wiki/Telephone_numbers_in_India), not an official source | 22 December 2026 |
| An Indian mobile number starts with 6, 7, 8 or 9 | General knowledge, no source found. The number is shown on the button before WhatsApp opens. | no |

The three price band limits in a new book (10,000, 50,000 and 200,000) are only a start. Change them in Settings.

## Install and run

You need Go 1.25 or later. There are no other dependencies.

```sh
go build -o rfq-inbox-quote-hit-rate-tracker .
./rfq-inbox-quote-hit-rate-tracker                            # customer form shut
./rfq-inbox-quote-hit-rate-tracker -form-addr 0.0.0.0:8081    # customer form open
```

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8080` | The shop's screens. **No password**: keep it on this computer. |
| `-form-addr` | empty (shut) | The customers' form. This address serves the form and nothing else. |
| `-data` | `./rfq-inbox-quote-hit-rate-tracker-data.json` | The data file. Drawings go in a folder beside it, ending in `-files`. |

Run the tests with `go test ./...`.

### Making the link reach customers

`0.0.0.0:8081` answers devices on your own network. For customers elsewhere, the form's address needs a
public https address, through a tunnel service or a reverse proxy. Point it at the **form's** address and
never at the shop's. The tool cannot tell whether this works from outside: test it from a phone with Wi-Fi
off, and look for the test in the inbox. The link stops working whenever the computer is off or offline.

## Where your data is

In the data file and the drawings folder, on this computer. To back up, stop the tool and copy both. The
tool makes no network connection of its own. Links to WhatsApp and email open only when you tap them, and
what you send then goes through that service.

The file holds customers' names, phone numbers, email addresses and drawings, and your costs. Anyone who can
log in to this computer as you, or as its administrator, can read them. So can anyone who can open the
shop's address. There is no screen for deleting an enquiry. If a customer asks you to erase their details,
you have to edit the data file yourself while the tool is stopped.

## Scope and accuracy: what it does NOT do

- It does not send messages. "Sent" means that you said so.
- It does not know about an enquiry nobody recorded, so an empty inbox does not prove there were none.
- One enquiry is one part and one quantity. For several quantities, the customer writes them in the notes.
- It adds no GST or VAT.
- It does not scan files for viruses. Files are only offered as downloads.
- Customers are matched by phone number or email. Names that differ by spelling mistakes are not noticed.
- The form takes at most 60 enquiries an hour in total, to stop a flood. After that it tells the customer to
  contact the shop.
- The hit rate shows what happened. It does not say what price would have won.

MIT licensed.
