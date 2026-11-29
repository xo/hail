package syntax

// This file ports src/parser/tests/pipelines.rs of brush-parser.

import "testing"

// TestParseSimplePipe ports the test parse_simple_pipe.
func TestParseSimplePipe(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_simple_pipe", "echo hello | grep world")
}

// TestParseMultiStagePipe ports the test parse_multi_stage_pipe.
func TestParseMultiStagePipe(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_multi_stage_pipe", "cat file | grep pattern | wc -l")
}

// TestParsePipeWithStderr ports the test parse_pipe_with_stderr.
func TestParsePipeWithStderr(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_pipe_with_stderr", "echo |& wc")
}

// TestParseTimedPipeline ports the test parse_timed_pipeline.
func TestParseTimedPipeline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_timed_pipeline", "time echo hello")
}

// TestParseTimedPipelinePosix ports the test parse_timed_pipeline_posix.
func TestParseTimedPipelinePosix(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_timed_pipeline_posix", "time -p echo hello")
}

// TestParseNegatedPipeline ports the test parse_negated_pipeline.
func TestParseNegatedPipeline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_negated_pipeline", "! echo hello")
}

// TestParseNegatedTimedPipeline ports the test parse_negated_timed_pipeline.
func TestParseNegatedTimedPipeline(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_negated_timed_pipeline", "time ! echo hello")
}

// TestParsePipeWithMultipleCommands ports the test parse_pipe_with_multiple_commands.
func TestParsePipeWithMultipleCommands(t *testing.T) {
	t.Parallel()
	checkParseSnapshot(t, "pipelines__parse_pipe_with_multiple_commands", "ls -la | head -10 | tail -5")
}
