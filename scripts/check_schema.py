#!/usr/bin/env python3
"""Check the SQLite baseline and the aligned PostgreSQL migration layout."""
from pathlib import Path
import sqlite3

migrations = Path(__file__).resolve().parents[1] / 'migrations'
sqlite_files = sorted(migrations.glob('*.up.sql'))
postgres_files = sorted((migrations / 'postgres').glob('*.up.sql'))
assert [p.name for p in postgres_files] == ['0000_functions.up.sql', *[p.name for p in sqlite_files]]
sql = '\n'.join(p.read_text(encoding='utf-8') for p in sqlite_files)
con = sqlite3.connect(':memory:')
con.execute('PRAGMA foreign_keys = ON')
con.executescript(sql)
tables = {row[0] for row in con.execute("select name from sqlite_master where type='table'")}
required = {'users','nodes','node_registration_categories','port_allocations','engines','engine_targets','engine_hopping_reservations','relay_routes',
            'config_revisions','tasks','metrics_history','metrics_history_old','metric_ingest_checkpoints','metric_history_partitions','tcp_probe_history','tcp_probe_history_old','node_daily_traffic','node_system_info','node_public_addresses','audit_logs','agent_credentials','status_publication','status_nodes','node_categories','node_category_members','status_exchange_rates'}
assert required.issubset(tables), required - tables
obsolete = {'deployments', 'metric_rollups', 'metrics_filesystems', 'metrics_filesystems_old',
            'node_addresses', 'proxy_services', 'relay_rules'}
assert not obsolete & tables, obsolete & tables
assert not con.execute('PRAGMA foreign_key_check').fetchall()
con.execute("INSERT INTO nodes (id,name,kind,created_at) VALUES ('n1','test','nat','2026-10-29T00:00:00Z')")
try:
    con.execute("INSERT INTO port_allocations (id,node_id,public_host,public_port,private_host,private_port,transport,owner,created_at) VALUES ('p1','n1','example.com',70000,'127.0.0.1',10001,'tcp','provider','2026-10-29T00:00:00Z')")
except sqlite3.IntegrityError:
    pass
else:
    raise AssertionError('Port range validation is missing')
for table in ('metrics_history', 'metrics_history_old'):
    columns = {row[1] for row in con.execute('PRAGMA table_info('+table+')')}
    assert {'cpu_avg','ram_used_avg','net_in_speed_max','last_sample_at','traffic_period_start','updated_at'} <= columns
    assert 'stats_json' not in columns

    assert {'ram_percent_sum','ram_percent_count','swap_percent_sum','swap_percent_count'} <= columns
    assert len(columns) == 36
    assert not any(c.endswith("_sampled_at") or c in {"cpu_count","metric_semantics","quality_flags","filter_revision","traffic_filter_revision"} for c in columns)

for table in ('tcp_probe_history', 'tcp_probe_history_old'):
    columns = {row[1] for row in con.execute('PRAGMA table_info('+table+')')}
    assert columns == {'node_id', 'bucket_start', 'sampled_at', 'targets_json'}

for table in tables - {'sqlite_sequence'}:
    primary_key = [row for row in con.execute(f'PRAGMA table_info("{table}")') if row[-1]]
    for _, name, data_type, not_null, _, _ in primary_key:
        assert not_null or len(primary_key) == 1 and data_type == 'INTEGER', (table, name)

print(f'SQLite migration syntax and checks OK; application tables={len(tables - {"sqlite_sequence"})}')
