import { useState } from 'react';
import { QUIZ } from '../content/quizzes';
import { Card, PageHeader } from '../components/ui';

/** Multiple-choice check. One answer per question; the explanation shows after each answer. */
export function LearnPage() {
  const [index, setIndex] = useState(0);
  const [picked, setPicked] = useState<number | null>(null);
  const [score, setScore] = useState(0);
  const done = index >= QUIZ.length;
  const q = QUIZ[index];

  function choose(option: number) {
    if (picked !== null) return;
    setPicked(option);
    if (option === q.answer) setScore((s) => s + 1);
  }

  function next() {
    setPicked(null);
    setIndex((i) => i + 1);
  }

  function restart() {
    setIndex(0);
    setPicked(null);
    setScore(0);
  }

  return (
    <>
      <PageHeader eyebrow="Check My Understanding" title="Check My Understanding" subtitle={`${QUIZ.length} questions about this project's code and README. One answer per question.`} />
      <div className="quiz-progress" role="progressbar" aria-label="Quiz progress" aria-valuemin={0} aria-valuemax={QUIZ.length} aria-valuenow={Math.min(index, QUIZ.length)}>
        <div className="quiz-progress-fill" style={{ width: `${(Math.min(index, QUIZ.length) / QUIZ.length) * 100}%` }} />
      </div>
      {done ? (
        <Card title="Result" className="quiz-result">
          <p className="score" data-testid="score">{score} / {QUIZ.length}</p>
          <p>{score === QUIZ.length ? 'All correct. The code and README agree with your answers.' : 'Review the explanations, then open Code explainer and try again.'}</p>
          <button type="button" className="btn btn-primary" onClick={restart}>Start again</button>
        </Card>
      ) : (
        <Card title={`Question ${index + 1} of ${QUIZ.length}`} className="quiz-card">
          <p className="quiz-question">{q.question}</p>
          <div className="options" role="radiogroup" aria-label="Answer options">
            {q.options.map((opt, i) => {
              const state = picked === null ? '' : i === q.answer ? 'option-correct' : i === picked ? 'option-wrong' : '';
              return (
                <button key={opt} type="button" role="radio" aria-checked={picked === i} className={`option ${state}`} disabled={picked !== null} onClick={() => choose(i)}>
                  <span className="option-letter" aria-hidden="true">{String.fromCharCode(65 + i)}</span>
                  <span>{opt}</span>
                </button>
              );
            })}
          </div>
          {picked !== null && (
            <div className="explain" role="status">
              <p><strong>{picked === q.answer ? 'Correct.' : 'Not quite.'}</strong> {q.explanation}</p>
              <button type="button" className="btn btn-primary" onClick={next}>{index + 1 === QUIZ.length ? 'See result' : 'Next question'}</button>
            </div>
          )}
        </Card>
      )}
    </>
  );
}
