# MIME parsing corpus

Real-world and hand-built messages for `TestCorpus` (M2 acceptance: ≥200
messages, no panic, ≥99% of subjects and bodies decoded correctly).

| Directory    | Origin | License |
|--------------|--------|---------|
| `mikel-mail` | [mikel/mail](https://github.com/mikel/mail) `spec/fixtures/emails` (path separators replaced by `_`) | MIT, see `mikel-mail/LICENSE` |
| `mimekit`    | [jstedfast/MimeKit](https://github.com/jstedfast/MimeKit) `UnitTests/TestData/messages` and `dkim/*.msg` (prefixed `dkim_`) | MIT, see `mimekit/LICENSE` |
| `mime4j`     | [apache/james-mime4j](https://github.com/apache/james-mime4j) `core/src/test/resources/testmsgs`; files prefixed `mimetools_` come from its `mimetools-testmsgs`, which originate in the Perl MIME-tools library | Apache-2.0 (`mime4j/LICENSE`, `mime4j/NOTICE`); MIME-tools messages also under the Artistic License (`mime4j/MIME-TOOLS-ARTISTIC-LICENSE.txt`) |
| `cpython`    | [python/cpython](https://github.com/python/cpython) `Lib/test/test_email/data/msg_*.txt` | PSF License, see `cpython/LICENSE` |
| `synthetic`  | Built by `scripts/mailcorpus/synthetic.py`: multilingual messages in legacy charsets as real clients send them | Same as Mailsail |

The files are test data only and are not shipped in the binary.

`golden.json` holds the expected subject and body of each message. It is
generated, not hand-edited:

```bash
python3 -I scripts/mailcorpus/synthetic.py internal/mail/mime/testdata/corpus/synthetic
python3 -I scripts/mailcorpus/golden.py internal/mail/mime/testdata/corpus
```

For the open-source messages the answer comes from Python's `email` package,
an independent implementation. `overrides.json` corrects the few cases where
Python's answer is wrong for a mail client (malformed headers, RFC 2046
"last alternative wins", the epilogue); each entry gives its reason.
