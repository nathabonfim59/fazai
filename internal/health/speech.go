package health

// With returns r and one more result. The daemon adds the ones it knows live, such as SpeechResult.
func (r Report) With(res Result) Report {
	return Report{Results: finish(append(append([]Result(nil), r.Results...), res))}
}

// SpeechResult is the optional speech check; problem says why fazai is silent, "" when speech is
// off or works.
func SpeechResult(problem string) Result {
	if problem == "" {
		return Result{Check: Speech, Status: OK, Summary: "Speech is off or works"}
	}
	return Result{Check: Speech, Status: Failed, Summary: problem}
}
