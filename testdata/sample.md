Here is a long paragraph with **bold words**, `inline code` and a [link to the docs](https://example.com/docs/getting-started/with/a/very/long/path?query=1234567890&other=abcdefghijklmnop) that certainly wraps on any normal terminal width, and more so on a narrow one.

## Install it

1. Run this command, which is deliberately long so that it wraps around the edge of the terminal window:

   ```bash
   docker run --rm -it --user 1000:1000 -v ~/data/config:/config/tool -e SOME_LONG_VARIABLE=value example/tool:1.71 copy source:path/to/files /restore/path/to/files --progress
   ```
2. Then open https://example.com/auth/login?client_id=9d1c250a-e61b-44d9-88ed-5944d1962f5e&response_type=code&redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&scope=user%3Aprofile and sign in.
   - A nested item with enough words in it to make sure it wraps at eighty columns or so, *really*.

```python
def greet(name):
    if name:
        print("hello, this is a long string literal which keeps going past the terminal edge", name, sep=" -- ")
	# tab indented

    return None
```

| Tool | What it does | Notes |
|---|---|---|
| `alpha` | Does the first thing, and explains it at some length here | none |
| beta | Second | A fairly long note about the second tool that wraps |

> A quoted line that is long enough to wrap when the terminal is narrow, as most quotes tend to be.

日本語のテキストも折り返されることがありますので、全角文字の幅を正しく扱えるかどうかをここで確認しておきます。絵文字 🎉 も。

Snake_case_names and 2 * 3 * 4 and `a  b` and C:\Users\me\file.txt stay. Last line.
