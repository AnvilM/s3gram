---
covers: [services/s3/internal/service/listing.go, services/s3/internal/api/list.go, services/s3/internal/repo/list.go]
---
# Listing

## Hidden objects
- A hidden object is left out by the key query itself, so it takes no place in a page and yields no common prefix (OBJ-20).

## Ordering
- Keys are stored as bytes and listed in byte order, which is the order S3 defines for UTF-8 keys.
- A prefix selects the key range from the prefix up to its successor.
- The successor of a prefix increments its last byte below `0xFF` and drops what follows; a prefix of only `0xFF` bytes has no successor and the range is open at the top.

## Pages
- A page holds at most `max-keys` entries; keys and common prefixes count together.
- `max-keys` defaults to 1000 and is capped at 1000; `0` answers an empty, not truncated page.
- The page is built from database reads of one entry more than still needed; the extra entry tells whether the page is truncated.
- `fetch-owner` is ignored; every entry has storage class `STANDARD`.
- `encoding-type=url` percent-encodes keys, prefixes and the delimiter in the answer.

## Delimiter
- A key that contains the delimiter after the prefix is rolled up into the common prefix that ends at the first delimiter.
- After a common prefix is emitted, the next read starts at the successor of that prefix, so the keys under it are never read one by one.
- A common prefix is emitted once however many keys it holds.

## Marker and continuation token
- `start-after` and the decoded continuation token are the same thing: the page starts after that key.
- When the marker is a common prefix, or a key inside one, the whole common prefix is skipped.
- The continuation token is opaque to clients: the base64 of the last emitted key or common prefix.
- The continuation token wins over `start-after` when both are sent.
- A token that is not valid base64 is `InvalidArgument`.

## Hidden objects
- An object with a hidden blob is filtered out by the key query, so it neither appears nor forms a common prefix.
- An object with an unavailable blob is listed like any other.
