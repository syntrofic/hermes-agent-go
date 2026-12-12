INSERT INTO sessions(id,source,started_at,session_key,profile_name,chat_id,message_count,parent_session_id) VALUES
 ('default-bad-label','local',1,'agent:main:local:dm:default','work',NULL,0,NULL),
 ('move-me','telegram',2,'agent:work:telegram:dm:65','default','65',1,NULL),
 ('foreign','local',3,'agent:gone:local:dm:404','gone',NULL,1,NULL),
 ('crossed','local',4,'agent:main:local:dm:crossed','default',NULL,0,'foreign');
INSERT INTO messages(session_id,role,content,timestamp) VALUES ('move-me','user','preserve this',2);
INSERT INTO gateway_routing(scope,session_key,entry_json,updated_at) VALUES
 ('bot','agent:gone:telegram:dm:99','{}',3);
