import json
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch
import collector as c
import pricing as p

class Pricing(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        root = Path(self.temp.name)
        c.OUT = root/'board.json'
        c.PRICES = root/'prices.json'
        c.RECENT.clear()
        c.CATALOG,c.STAMP = {},None
        self.db = c.sqlite3.connect(':memory:')
        self.addCleanup(self.db.close)
        c.setup(self.db)
        self.rate = p.normalize({"data":[{"id":"openai/gpt-test","pricing":{
          "prompt":"0.000002","input_cache_read":"0.0000005","completion":"0.000010",
          "input_cache_write":"0.000003","overrides":[{"min_prompt_tokens":500,"prompt":"0.000004"}]}}]},True)
        self.feed = {"OpenRouter":{"updated":int(time.time()),"models":self.rate}}
        c.PRICES.write_text(json.dumps(self.feed))
        c.reload_prices(self.db,True)
        self.ev = dict(model="gpt-test",tokens=dict(input_tokens=400,cached_tokens=200,output_tokens=100))
    def snapshot(self):
        c.snapshot(self.db)
        return json.loads(c.OUT.read_bytes())
    def test_dedup(self):
        ev=dict(self.ev,request_id='1')
        c.record(self.db,ev)
        c.record(self.db,ev)
        self.assertAlmostEqual(self.snapshot()['estimates'][0][3],0.0015)
        c.record(self.db,dict(ev,cost_details=dict(cost_in_usd_ticks=30000000)))
        c.record(self.db,dict(ev,tokens=dict(input_tokens=450,output_tokens=200)))
        self.assertEqual(self.snapshot()['estimates'],[])
        self.assertEqual(self.snapshot()['rows'][0][-2:],[0.003,1])
    def test_key_isolation_and_replacement(self):
        legacy = dict(self.ev,api_key="fake-legacy-example",request_id="shared")
        managed = dict(self.ev,api_key="managed-abcdef01234567",request_id="shared")
        c.record(self.db,legacy)
        c.record(self.db,managed)
        c.record(self.db,dict(legacy,cost_details=dict(cost=.02)))
        c.record(self.db,dict(self.ev,failed=True))
        j=self.snapshot()
        self.assertNotIn(legacy['api_key'],json.dumps(j))
        self.assertNotIn(managed['api_key'],json.dumps(j))
        self.assertEqual(j['rows'][0][2],3)
        self.assertEqual(len(j['byKey']),2)
        self.assertAlmostEqual(j['byKey']['abcdef01234567']['estimates'][0][3],.0015)
        group=j['byKey'][c.key_id(legacy)]
        self.assertEqual(group['rows'][0][2],1)
        self.assertAlmostEqual(group['rows'][0][-2],.02)
        self.assertEqual(group['estimates'],[])
    def test_mixed(self):
        c.record(self.db,self.ev)
        c.record(self.db,dict(self.ev,cost_details=dict(cost=0)))
        c.record(self.db,dict(self.ev,failed=True))
        c.record(self.db,dict(self.ev,cost_details=dict(cost=0.15,cost_in_usd_ticks=1500000000)))
        j=self.snapshot()
        self.assertEqual(sum(e[2] for e in j['estimates']),1)
        self.assertEqual(sum(r[-1] for r in j['rows']),2)
        self.assertEqual(sum(r[-2] for r in j['rows']),0.15)
    def test_backfill(self):
        c.CATALOG={}
        c.record(self.db,self.ev)
        c.record(self.db,dict(self.ev,model='gpt-unknown'))
        c.reload_prices(self.db,True)
        self.feed['OpenRouter']['models']['gpt-test']['input']=100.
        c.PRICES.write_text(json.dumps(self.feed))
        c.reload_prices(self.db,True)
        j=self.snapshot()
        self.assertEqual(len(j['estimates']),1)
        self.assertAlmostEqual(j['estimates'][0][-1],0.0015)
        self.assertIsNone(c.price_for('gpt-test-unknown'))
    def test_tiers(self):
        r=c.price_for('gpt-test(high)')
        self.assertAlmostEqual(c.estimate(r,600,0,100,100),0.00195)
        self.assertAlmostEqual(c.estimate(r,600,0,100,100,aggregate=True),0.00115)
        self.assertIsNone(c.estimate(r,0,0,0))
    def test_image(self):
        r=p.normalize({'gpt-image-test':dict(litellm_provider='openai',mode='image_generation',input_cost_per_token=5e-6,
          output_cost_per_image_token=3e-5,input_cost_per_image_token=8e-6,cache_read_input_image_token_cost=2e-6)},False)
        self.assertAlmostEqual(c.estimate(r['gpt-image-test'],200,100,20,0,100,20),.00418)
    def test_failover(self):
        def fail(_):
            raise TimeoutError()
        before=c.PRICES.read_bytes()
        self.assertFalse(p.sync(c.PRICES,fail))
        self.assertEqual(before,c.PRICES.read_bytes())
        self.assertEqual(p.sync(c.PRICES,lambda src: {} if src=='OpenRouter' else {str(i):self.rate['gpt-test'] for i in range(100)}),1)
        self.assertIn('gpt-test',json.loads(c.PRICES.read_bytes())['OpenRouter']['models'])
        self.assertEqual(p.normalize({'data':[{'id':'openai/gpt-test','pricing':{'prompt':'NaN','completion':'-1'}}]},True),{})
        c.PRICES.write_bytes(b'{')
        c.reload_prices(self.db)
        self.assertIsNotNone(c.price_for('gpt-test'))

if __name__=='__main__':
    unittest.main()
