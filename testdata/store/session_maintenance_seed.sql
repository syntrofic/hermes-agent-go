UPDATE sessions SET session_key='agent:main:cli:'||id;
UPDATE sessions SET system_prompt='Short 🍇',tool_names='["skill_manage"]' WHERE id='sess-alpha';
UPDATE sessions SET system_prompt='## Skill Safety Rule',tool_names='["skill_manage"]' WHERE id='sess-beta';
UPDATE sessions SET system_prompt='not evidence',tool_names='["memory"]' WHERE id='sess-gamma';
UPDATE sessions SET system_prompt='not evidence',tool_names='["skill_manage",null]' WHERE id='sess-cron';
UPDATE sessions SET system_prompt='user tools',tool_names='["terminal"]' WHERE id='sess-empty';
INSERT INTO system_prompts(hash,prompt) VALUES ('pin','{"tools":[{"type":"function","function":{"name":"skill_manage"}}]}'),('short','Incomplete');
UPDATE sessions SET system_prompt_hash='short',tool_names='pin' WHERE id='sess-hidden';
INSERT INTO messages(id,session_id,role,content,tool_calls,timestamp) VALUES
    (100,'sess-alpha','assistant',' [memory] ','[]',101),
    (101,'sess-alpha','assistant','[foo.bar-v2]','[{}]',102),
    (102,'sess-alpha','assistant','[1start]','[{}]',103),
    (103,'sess-alpha','assistant','[text]','',104),
    (104,'sess-alpha','assistant','[text] done','[{}]',105),
    (105,'sess-alpha','tool','[memory]','[{}]',106);
INSERT INTO sessions(id,source,started_at,session_key,chat_id,user_id,parent_session_id,profile_name) VALUES
    ('a','telegram',100,'agent:main:telegram:dm:8','8','u',NULL,NULL),
    ('b','telegram',120,NULL,NULL,'u',NULL,NULL),
    ('c','discord',130,'agent:main:discord:dm:9','9','v',NULL,NULL),
    ('d','discord',2000,NULL,NULL,'v','c',NULL),
    ('e','teams',2100,NULL,NULL,'w','c',NULL),
    ('f','signal',2200,'agent:main:signal:dm:6','6','x',NULL,NULL),
    ('g','signal',2201,NULL,NULL,'x','f',NULL),
    ('h','signal',2202,NULL,NULL,'x','f',NULL),
    ('i','slack',2300,'agent:sibling:slack:dm:3','3','y',NULL,'sibling'),
    ('j','slack',2301,NULL,NULL,'y','i',NULL);
INSERT INTO messages(session_id,role,content,timestamp) SELECT id,'user','hello',started_at+1 FROM sessions WHERE length(id)=1;
