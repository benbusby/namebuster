# Namebuster

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Tests](https://github.com/benbusby/namebuster/actions/workflows/tests.yml/badge.svg)](https://github.com/benbusby/namebuster/actions/workflows/tests.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/benbusby/namebuster)](https://goreportcard.com/report/github.com/benbusby/namebuster)

Generates a list of possible usernames given a list of names, a url, or a file.

When given a url, namebuster crawls the whole site, finds the people mentioned in it and prints their likely usernames, most probable first.

## Install
Go (1.24+): `go install github.com/benbusby/namebuster@latest`

Python ([PyPI](https://pypi.org/project/namebuster/) -- no longer maintained): `pip install namebuster`

## Usage
### Command Line
```
namebuster [options] <url|file|names>

Example (url):   namebuster https://sauna.htb
Example (names): namebuster "John Broccoli, Diana Mango"
Example (file):  namebuster document.pdf
```

Usernames go to stdout and progress to stderr, so the output can be redirected to a file. Run `namebuster -h` for every option. The most useful ones:

| Option | Meaning | Default |
| --- | --- | --- |
| `-o FILE` | Save usernames to a file | stdout |
| `-names` / `-json` | Print the people found / everything as JSON | off |
| `-format LIST` | Only these formats, e.g. `f.last,flast` | all |
| `-level LEVEL` | Confidence needed: `high`, `medium`, `low` | `medium` |
| `-case` | Add Capitalized and UPPERCASE variants | off |
| `-passes N` | Crawling passes, see below | `3` |
| `-w FILE` | Wordlist for hidden paths | built in |
| `-H "K: V"`, `-proxy URL`, `-k` | Extra header, proxy, accept invalid certificates | none |

### Crawling
1. **Links:** follows links on the same host, `robots.txt`, `sitemap.xml`, parent directories, HTML comments and endpoints mentioned in JavaScript.
2. **Hidden paths:** requests common pages that nothing links to (`team`, `staff`, `about-us`...). This sends hundreds of requests. Use `-passes 1` to avoid it.
3. **Second look:** downloads the pages again with a mobile user agent and re-reads everything with looser rules.

Names are read from text, attributes, comments, JSON, scripts, email addresses, image file names, and PDF and Office documents, including their metadata. If an address like `j.broccoli@` appears next to "John Broccoli", the `f.last` format is listed first for everybody.

Only use it against systems you are authorized to test.

### Example
For each discovered name, namebuster will generate around 30 possible usernames (about three times as many with `-case`). You can then use this list with a tool like [kerbrute](https://github.com/ropnop/kerbrute), for example (originally used for the [Sauna](https://app.hackthebox.com/machines/Sauna) machine on [HackTheBox](https://hackthebox.com)):

```bash
[ benbusby : ~/test ]
$ namebuster https://sauna.htb > usernames.txt
[ benbusby : ~/test ]
$ ./kerbrute_linux_amd64 userenum ./usernames.txt -d DOMAIN.LOCAL --dc sauna.htb

    __             __               __
   / /_____  _____/ /_  _______  __/ /____
  / //_/ _ \/ ___/ __ \/ ___/ / / / __/ _ \
 / ,< /  __/ /  / /_/ / /  / /_/ / /_/  __/
/_/|_|\___/_/  /_.___/_/   \__,_/\__/\___/

Version: v1.0.3 (9dad6e1) - 02/18/20 - Ronnie Flathers @ropnop

2020/02/18 23:47:59 >  Using KDC(s):
2020/02/18 23:47:59 >  	domain.com:88

2020/02/18 23:47:59 >  [+] VALID USERNAME:	 fsmith@DOMAIN.LOCAL
2020/02/18 23:47:59 >  Done! Tested 125 usernames (1 valid) in 1.585 seconds
```

## Data
The first name and surname lists come mostly from the 1990 US Census, through the [names](https://pypi.org/project/names/) package.
