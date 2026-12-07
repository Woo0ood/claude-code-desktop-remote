# python3 scripts/keys.py new-keys.json — run from web/. Adds {"key": ["中文", "English"], ...} to both languages, sorted.
import json,sys
d=json.load(open(sys.argv[1],encoding='utf-8'))
for f,i in (('zh-CN',0),('en',1)):
    p=f'src/i18n/{f}.json'; j=json.load(open(p,encoding='utf-8')); j.update({k:v[i] for k,v in d.items()}); j=dict(sorted(j.items()))
    json.dump(j,open(p,'w',encoding='utf-8'),ensure_ascii=False,indent=1); open(p,'a').write('\n')
