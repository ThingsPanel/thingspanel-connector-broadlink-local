import json,pathlib,sys
r=pathlib.Path(__file__).resolve().parent
expected=json.loads((r/'expected-lock.json').read_text())
actual=json.loads((r/'locked-images.json').read_text())
assert actual==expected,'immutable archive reconstruct differs'
print('PASS locked 3 images, 6 immutable archives, 30 compressed layers and 30 diff IDs')
