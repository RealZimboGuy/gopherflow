package config

import (
	"os"
	"strconv"
)

const DATABASE_TYPE = "GFLOW_DATABASE_TYPE"
const DATABASE_URL = "GFLOW_DATABASE_URL"
const DATABASE_SQLLITE_FILE_NAME = "GFLOW_DATABASE_SQLLITE_FILE_NAME"
const ENGINE_SERVER_WEB_PORT = "GFLOW_ENGINE_SERVER_WEB_PORT"
const ENGINE_CHECK_DB_INTERVAL = "GFLOW_ENGINE_CHECK_DB_INTERVAL"
const ENGINE_STUCK_WORKFLOWS_INTERVAL = "GFLOW_ENGINE_STUCK_WORKFLOWS_INTERVAL"
const ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES = "GFLOW_ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES"
const ENGINE_ORPHAN_WORKFLOWS_INTERVAL = "GFLOW_ENGINE_ORPHAN_WORKFLOWS_INTERVAL"           //how often a node looks for workflows it holds but is not running
const ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER = "GFLOW_ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER" //how long such a workflow must be untouched before it is released
const ENGINE_BATCH_SIZE = "GFLOW_ENGINE_BATCH_SIZE"                                         //number of workflows to pull from the database at a time
const ENGINE_EXECUTOR_GROUP = "GFLOW_ENGINE_EXECUTOR_GROUP"                                 //the group id of the exexutor that it will process jobs from
const ENGINE_EXECUTOR_SIZE = "GFLOW_ENGINE_EXECUTOR_SIZE"                                   //number of workers to run ie the parallel nature of the jobs
const ENGINE_LOW_PRIORITY_MAX_PERCENT = "GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT"             //share of the workers low-priority work may hold (queued or running), 0 pauses it, 100 is no cap; default 50
const WEB_SESSION_EXPIRY_HOURS = "GFLOW_WEB_SESSION_EXPIRY_HOURS"
const WEB_COOKIE_SECURE = "GFLOW_WEB_COOKIE_SECURE"                     //auto (default): Secure over HTTPS or behind an HTTPS proxy; true or false forces it
const ENGINE_STATS_RETENTION_DAYS = "GFLOW_ENGINE_STATS_RETENTION_DAYS" //days of executor_stats rows to keep
const ENGINE_STATS_FLUSH_INTERVAL = "GFLOW_ENGINE_STATS_FLUSH_INTERVAL" //how often each executor writes an executor_stats row
const ENGINE_SHUTDOWN_TIMEOUT = "GFLOW_ENGINE_SHUTDOWN_TIMEOUT"         //how long a stopping node waits for running workflows to finish their state, default 30s
const MAINTENANCE_ENABLED = "GFLOW_MAINTENANCE_ENABLED"                 //run the built-in maintenance (archive) workflow, default true

const DATABASE_TYPE_POSTGRES = "POSTGRES"
const DATABASE_TYPE_MYSQL = "MYSQL"
const DATABASE_TYPE_SQLLITE = "SQLLITE"

func GetSystemSettingInteger(settingKey string) int {
	val := GetSystemSettingString(settingKey)
	if val != "" {
		intValue, err := strconv.Atoi(val)
		if err != nil {
			panic("Invalid configuration for " + settingKey + ": " + val + " is not an integer")
		}
		return intValue
	}

	//throw an exception
	return 0
}

func GetSystemSettingString(settingKey string) string {
	val := os.Getenv(settingKey)
	if val != "" {
		return val
	}
	if settingKey == ENGINE_CHECK_DB_INTERVAL {
		return "3s" // default to 5 seconds
	}
	if settingKey == ENGINE_STUCK_WORKFLOWS_INTERVAL {
		return "60s" // default to 60 seconds
	}
	if settingKey == ENGINE_ORPHAN_WORKFLOWS_INTERVAL {
		return "60s"
	}
	if settingKey == ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER {
		return "5m"
	}
	if settingKey == ENGINE_BATCH_SIZE {
		return "15" // default to 5 seconds
	}
	if settingKey == ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES {
		return "5" // default to 5 minutes
	}
	if settingKey == ENGINE_EXECUTOR_SIZE {
		return "15" // default to 5
	}
	if settingKey == ENGINE_LOW_PRIORITY_MAX_PERCENT {
		return "50"
	}
	if settingKey == ENGINE_EXECUTOR_GROUP {
		return "default"
	}
	if settingKey == ENGINE_SERVER_WEB_PORT {
		return "8080"
	}
	if settingKey == WEB_SESSION_EXPIRY_HOURS {
		return "1"
	}
	if settingKey == WEB_COOKIE_SECURE {
		return "auto"
	}
	if settingKey == ENGINE_STATS_RETENTION_DAYS {
		return "7"
	}
	if settingKey == ENGINE_STATS_FLUSH_INTERVAL {
		return "60s"
	}
	if settingKey == ENGINE_SHUTDOWN_TIMEOUT {
		return "30s"
	}
	if settingKey == MAINTENANCE_ENABLED {
		return "true"
	}
	if settingKey == DATABASE_SQLLITE_FILE_NAME {
		return "./gflow.db"
	}
	return ""
}
