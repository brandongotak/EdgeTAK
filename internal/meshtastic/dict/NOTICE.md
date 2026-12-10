# TAKPacket v2 compression dictionaries

`dict_non_aircraft.zstd` and `dict_aircraft.zstd` are the zstd dictionaries
Meshtastic radios and apps use for TAKPacket v2 (port 78), copied unchanged
from [meshtastic/TAKPacket-SDK](https://github.com/meshtastic/TAKPacket-SDK)
v0.11.0 (`dictionaries/`).

They are licensed under the GNU General Public License v3.0, as the SDK is.
EdgeTAK, under the GNU Affero General Public License v3.0, includes them as
section 13 of both licenses allows.

| File | Dictionary ID | SHA-256 |
|------|---------------|---------|
| dict_non_aircraft.zstd | 0 | 541f70bbf325ff257482d139e525e480e945e70ea66a4c1b3ef85e46bbafc17f |
| dict_aircraft.zstd | 1 | 5477567093edf4209c14e6d5d76895ac95df6b12ed092cc2cb540a65bb8404ce |

The `.bin` and `.xml` files in `../testdata` are test vectors from the same
SDK (`testdata/golden`, `testdata/cot_xml`), under the same license.
