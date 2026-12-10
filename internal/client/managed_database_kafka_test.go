package client

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestManagedDatabaseDecodesWhatTheNewEnginesReturn(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/managed-databases/md1":
			_, _ = w.Write([]byte(`{"uuid":"md1","project_id":3,"name":"events","engine":"kafka","version":"4.3","topology":"kraft",
				"replicas":1,"status":"active","endpoint_host":"k.example.net","endpoint_port":9092,"backup_enabled":true,
				"backup_schedule_cron":"0 4 * * *","backup_hour_utc":4,"backup_retention_days":7,"billing_type":"hourly",
				"protected":false,"allowed_cidrs":["203.0.113.0/24"],"read_host":null}`))
		case "/managed-databases/md1/credentials":
			_, _ = w.Write([]byte(`{"host":"k.example.net","read_host":null,"port":9092,"username":"admin","password":"x","uri":"k.example.net:9092",
				"endpoints":[{"name":"bootstrap","role":"bootstrap","protocol":"kafka","host":"k.example.net","port":9092,"tls":true},
				{"name":"schema-registry","role":"schema_registry","protocol":"https","host":"k.example.net","port":8081,"tls":true}],
				"connection_options":{"security_protocol":"SASL_SSL","sasl_mechanism":"SCRAM-SHA-512"}}`))
		default:
			_, _ = w.Write([]byte(`[{"location_name":"eu-bcn-1","location_description":"","plans":[{"uuid":"p1","name":"k.small","engine":"kafka",
				"cpu":2,"memory_gb":4,"storage_gb":80,"max_replicas":1,"price_per_hour":0.1,"versions":["4.3"],
				"limits":{"max_partitions":300,"producer_byte_rate":null}}]}]`))
		}
	})
	ctx := context.Background()

	md, err := c.ManagedDatabases.Get(ctx, "md1")
	if err != nil {
		t.Fatal(err)
	}
	if md.BackupHourUTC == nil || *md.BackupHourUTC != 4 || !reflect.DeepEqual(md.AllowedCIDRs, []string{"203.0.113.0/24"}) {
		t.Errorf("got %+v", md)
	}

	creds, err := c.ManagedDatabases.GetCredentials(ctx, "md1")
	if err != nil {
		t.Fatal(err)
	}
	if len(creds.Endpoints) != 2 || creds.SchemaRegistryURL() != "https://k.example.net:8081" || creds.Endpoints[0].Role != "bootstrap" || !creds.Endpoints[0].TLS ||
		creds.ConnectionOptions["sasl_mechanism"] != "SCRAM-SHA-512" || creds.ReadHost != nil {
		t.Errorf("got %+v", creds)
	}

	plans, err := c.ManagedDatabases.ListPlans(ctx, "kafka")
	if err != nil {
		t.Fatal(err)
	}
	p := plans[0].Plans[0]
	if !reflect.DeepEqual(p.Versions, []string{"4.3"}) || p.Limits["max_partitions"] == nil || *p.Limits["max_partitions"] != 300 ||
		p.Limits["producer_byte_rate"] != nil {
		t.Errorf("got %+v", p)
	}
}

func TestManagedDatabaseUpdateSendsAllowedNetworksOrAnExplicitNull(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"detail":"ok"}`))
	})
	ctx := context.Background()
	hour := 5

	if err := c.ManagedDatabases.Update(ctx, "md1", &UpdateManagedDatabaseRequest{
		AllowedCIDRs: []string{"203.0.113.0/24"}, Backup: &ManagedDatabaseBackupUpdate{HourUTC: &hour},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.ManagedDatabases.Update(ctx, "md1", &UpdateManagedDatabaseRequest{OpenToAnyAddress: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.ManagedDatabases.Update(ctx, "md1", &UpdateManagedDatabaseRequest{Name: strPtr("other")}); err != nil {
		t.Fatal(err)
	}

	want := []map[string]interface{}{
		{"allowed_cidrs": []interface{}{"203.0.113.0/24"}, "backup": map[string]interface{}{"hour_utc": float64(5)}},
		{"allowed_cidrs": nil},
		{"name": "other"},
	}
	for i, w := range want {
		if (*reqs)[i].Method != http.MethodPatch || !reflect.DeepEqual((*reqs)[i].Body, w) {
			t.Errorf("request %d: %s %v, want %v", i, (*reqs)[i].Method, (*reqs)[i].Body, w)
		}
	}
}

func TestManagedDatabaseCreateSendsBackupHourAndAllowedNetworks(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"detail":"ok","uuid":"md1","name":"db","engine":"clickhouse","version":"26.8","status":"provisioning"}`))
	})
	hour := 3
	_, err := c.ManagedDatabases.Create(context.Background(), &CreateManagedDatabaseRequest{
		ProjectID: 1, Name: "db", Engine: "clickhouse", Version: "26.8", PlanUUID: "p1",
		Backup: &ManagedDatabaseBackup{HourUTC: &hour, RetentionDays: 10}, AllowedCIDRs: []string{"203.0.113.7"},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := (*reqs)[0].Body
	backup, _ := body["backup"].(map[string]interface{})
	if backup["hour_utc"] != float64(3) || backup["retention_days"] != float64(10) {
		t.Errorf("backup: %v", body)
	}
	if _, ok := backup["schedule_cron"]; ok {
		t.Errorf("the API refuses schedule_cron: %v", backup)
	}
	if !reflect.DeepEqual(body["allowed_cidrs"], []interface{}{"203.0.113.7"}) {
		t.Errorf("allowed_cidrs: %v", body)
	}
}

func TestManagedDatabaseUserAccess(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"uuid":"u1","username":"reader","status":"active","access_level":"read","database_scope":["app","logs"]},
				{"uuid":"u2","username":"all","status":"active","access_level":"write","database_scope":null}]`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"uuid":"u1","username":"reader","password":"p","status":"pending"}`))
	})
	ctx := context.Background()

	if _, err := c.ManagedDatabases.CreateUser(ctx, "md1", &CreateManagedDatabaseUserRequest{
		Username: "reader", AccessLevel: "read", DatabaseScope: []string{"app", "logs"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ManagedDatabases.CreateUser(ctx, "md1", &CreateManagedDatabaseUserRequest{Username: "plain"}); err != nil {
		t.Fatal(err)
	}
	if err := c.ManagedDatabases.UpdateUser(ctx, "md1", "u1", &UpdateManagedDatabaseUserRequest{AccessLevel: "admin", AllDatabases: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.ManagedDatabases.UpdateUser(ctx, "md1", "u1", &UpdateManagedDatabaseUserRequest{DatabaseScope: []string{"app"}}); err != nil {
		t.Fatal(err)
	}

	r := *reqs
	if !reflect.DeepEqual(r[0].Body, map[string]interface{}{
		"username": "reader", "access_level": "read", "database_scope": []interface{}{"app", "logs"},
	}) {
		t.Errorf("create: %v", r[0].Body)
	}
	if !reflect.DeepEqual(r[1].Body, map[string]interface{}{"username": "plain"}) {
		t.Errorf("a user without level or scope must send neither (other engines refuse them): %v", r[1].Body)
	}
	if r[2].Method != http.MethodPatch || r[2].Path != "/managed-databases/md1/users/u1" ||
		!reflect.DeepEqual(r[2].Body, map[string]interface{}{"access_level": "admin", "database_scope": nil}) {
		t.Errorf("update to every database: %+v", r[2])
	}
	if !reflect.DeepEqual(r[3].Body, map[string]interface{}{"database_scope": []interface{}{"app"}}) {
		t.Errorf("update scope: %v", r[3].Body)
	}

	users, err := c.ManagedDatabases.ListUsers(ctx, "md1")
	if err != nil {
		t.Fatal(err)
	}
	if users[0].AccessLevel != "read" || len(users[0].DatabaseScope) != 2 || users[1].DatabaseScope != nil {
		t.Errorf("got %+v", users)
	}
}

func TestManagedDatabaseTopics(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[{"uuid":"t1","name":"orders","partitions":6,"replication_factor":1,"retention_ms":null,
				"retention_bytes":1073741824,"cleanup_policy":"delete","max_message_bytes":null,"source":"panel","status":"active"}]`))
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"detail":"ok","uuid":"t1","name":"orders","status":"pending"}`))
		default:
			_, _ = w.Write([]byte(`{"detail":"ok","uuid":"t1","name":"orders","status":"pending"}`))
		}
	})
	ctx := context.Background()
	retention := int64(86400000)

	created, err := c.ManagedDatabases.CreateTopic(ctx, "md1", &CreateManagedDatabaseTopicRequest{
		Name: "orders", Partitions: 6, RetentionMs: &retention, CleanupPolicy: "compact",
	})
	if err != nil || created.UUID != "t1" || created.Status != "pending" {
		t.Fatalf("got %+v, %v", created, err)
	}
	partitions := 12
	if err := c.ManagedDatabases.UpdateTopic(ctx, "md1", "t1", &UpdateManagedDatabaseTopicRequest{
		Partitions: &partitions, ResetToDefault: []string{"retention_ms", "max_message_bytes"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.ManagedDatabases.DeleteTopic(ctx, "md1", "t1"); err != nil {
		t.Fatal(err)
	}
	topic, err := c.ManagedDatabases.GetTopic(ctx, "md1", "t1")
	if err != nil || topic.RetentionMs != nil || *topic.RetentionBytes != 1073741824 || topic.MaxMessageBytes != nil || topic.Source != "panel" {
		t.Fatalf("got %+v, %v", topic, err)
	}
	if _, err := c.ManagedDatabases.GetTopic(ctx, "md1", "missing"); err == nil {
		t.Fatal("a topic that is not listed is not found")
	}

	r := *reqs
	if r[0].Method != http.MethodPost || r[0].Path != "/managed-databases/md1/topics" ||
		!reflect.DeepEqual(r[0].Body, map[string]interface{}{
			"name": "orders", "partitions": float64(6), "retention_ms": float64(86400000), "cleanup_policy": "compact",
		}) {
		t.Errorf("create: %+v", r[0])
	}
	if r[1].Method != http.MethodPatch || r[1].Path != "/managed-databases/md1/topics/t1" ||
		!reflect.DeepEqual(r[1].Body, map[string]interface{}{"partitions": float64(12), "retention_ms": nil, "max_message_bytes": nil}) {
		t.Errorf("update: %+v", r[1])
	}
	if r[2].Method != http.MethodDelete || r[2].Path != "/managed-databases/md1/topics/t1" {
		t.Errorf("delete: %+v", r[2])
	}
}

func TestTopicUpdateRefusesToResetWhatHasNoDefault(t *testing.T) {
	_, err := json.Marshal(UpdateManagedDatabaseTopicRequest{ResetToDefault: []string{"partitions"}})
	if err == nil {
		t.Fatal("partitions has no default to go back to")
	}
}

func TestManagedDatabaseACLs(t *testing.T) {
	c, reqs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(`[{"uuid":"a1","user_uuid":"u1","role":"consumer","topic_pattern_type":"prefixed","topic_pattern":"orders.",
				"group_pattern_type":null,"group_pattern":null,"status":"active"}]`))
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"detail":"ok","uuid":"a1","status":"pending"}`))
		default:
			_, _ = w.Write([]byte(`{"detail":"ok"}`))
		}
	})
	ctx := context.Background()

	acl, err := c.ManagedDatabases.CreateACL(ctx, "md1", &CreateManagedDatabaseACLRequest{
		UserUUID: "u1", Role: "consumer", TopicPatternType: "prefixed", TopicPattern: "orders.",
	})
	if err != nil || acl.UUID != "a1" || acl.Status != "pending" {
		t.Fatalf("got %+v, %v", acl, err)
	}
	if err := c.ManagedDatabases.DeleteACL(ctx, "md1", "a1"); err != nil {
		t.Fatal(err)
	}
	got, err := c.ManagedDatabases.GetACL(ctx, "md1", "a1")
	if err != nil || got.UserUUID != "u1" || got.GroupPattern != nil || got.TopicPatternType != "prefixed" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := c.ManagedDatabases.GetACL(ctx, "md1", "nope"); err == nil {
		t.Fatal("a rule that is not listed is not found")
	}

	r := *reqs
	if !reflect.DeepEqual(r[0].Body, map[string]interface{}{
		"user_uuid": "u1", "role": "consumer", "topic_pattern_type": "prefixed", "topic_pattern": "orders.",
	}) {
		t.Errorf("without group the body must not carry it: %v", r[0].Body)
	}
	if r[1].Method != http.MethodDelete || r[1].Path != "/managed-databases/md1/acls/a1" {
		t.Errorf("delete: %+v", r[1])
	}
}

func strPtr(s string) *string { return &s }
