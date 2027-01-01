# S3: professor registers both cache commands and takes the cache option and keep-warm environment setting (R1).
# shellcheck shell=bash disable=SC2034
LAB_PLUGIN=professor
LAB_ROWS=(R1)
LAB_MODEL=haiku
LAB_CAP_USD=0.25
LAB_EST_USD=0.02
LAB_WALL_S=300
LAB_ENV=(PROFESSOR_KEEPWARM=0)
LAB_LOGGER=no
lab_options '{"subagentTtl":"1h"}'

lab_scenario() {
  local stdout='select(.type == "user" and (tostring | contains("<local-command-stdout>")))'
  beat cache -- slash '/cache'
  beat cache-option --needs cache -- transcript_has "$stdout | select(tostring | contains(\"agents 1h (option subagentTtl\"))"
  beat keepwarm -- slash '/keepwarm status'
  beat keepwarm-env --needs keepwarm -- transcript_has "$stdout | select(tostring | contains(\"off (launch default)\"))"
}
