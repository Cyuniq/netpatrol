-- Equal bounds select the state at one instant. Compare in nanoseconds
-- before converting the returned timestamps to browser milliseconds.
WITH intervals AS (
 SELECT s.device_id,s.area_id,s.state,s.start_ns,
 CASE WHEN s.ending='open' AND s.end_ns < ?3*1000000 THEN s.last_ns
      WHEN s.ending='open' THEN min(s.end_ns,?3*1000000) ELSE s.end_ns END AS finish,
 CASE WHEN s.ending='open' AND s.end_ns < ?3*1000000 THEN 'gap' ELSE s.ending END AS ending
 FROM patrol_spans s WHERE s.end_ns>=?1*1000000
 AND s.start_ns < CAST(?2 AS INTEGER)*1000000 + (?1=?2) AND (?4=0 OR s.area_id=?4)
), selected AS (
 SELECT device_id,area_id,state,start_ns,finish,ending FROM intervals
 WHERE finish>?1*1000000 OR (?1<?2 AND start_ns>=?1*1000000)
 OR (?1=?2 AND finish=?1*1000000 AND ending IN ('open','gap'))
 UNION ALL SELECT id,area_id,'',0,0,'' FROM devices WHERE ?4=0 OR area_id=?4
)
SELECT d.id AS device,d.name AS name,d.code AS code,s.area_id AS area,s.state,
 s.start_ns/1000000 AS start,s.finish/1000000 AS finish,s.ending
FROM selected s JOIN devices d ON d.id=s.device_id ORDER BY d.id,s.start_ns
