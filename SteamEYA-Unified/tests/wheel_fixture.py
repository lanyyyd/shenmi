import json
from pathlib import Path
def fixture_wheels(dishes):
    src=(Path(__file__).resolve().parents[1]/'server-go/routes_wheels.go').read_text()
    drinks=json.loads(src.split('const wheelDefaultDrinks = `',1)[1].split('`',1)[0])
    shared=dict(visibility='public',editable=True,revision=1,viewers=[],excludedDishIds=[])
    return dict(wheels=[dict(shared,id=1,kind='food',name='今天吃点啥',autoDishes=True,items=[]),
                        dict(shared,id=2,kind='drink',name='今天喝点啥',autoDishes=False,items=drinks)],dishes=dishes)
