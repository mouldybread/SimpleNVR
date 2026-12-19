import os, sys, unittest
sys.path.insert(0, os.path.dirname(__file__))
import analysis as A


def sample(t, abs_, **kw):
    v = {'v': 1, 'src': '/api/recordings/open/x/snapshot.mp4?frags=3', 'ct': 0, 'dur': 50, 'abs': abs_, 'paused': False,
         'ended': False, 'seeking': False, 'ready': 4, 'err': None}
    v.update(kw)
    return {'t': t, 'playing': True, 'video': v}


def run(start_t, start_abs, seconds, step=100):
    return [sample(start_t + i * step, start_abs + i * step) for i in range(int(seconds * 1000 / step) + 1)]


class Jumps(unittest.TestCase):
    def test_steady_playback_has_no_jump(self):
        self.assertEqual(A.detect_jumps(run(0, 1_000_000, 5), []), [])

    def test_back_jump_without_cause_is_unexplained(self):
        s = run(0, 1_000_000, 2) + run(2100, 1_000_000 + 2100 - 20000, 2)
        jumps = A.detect_jumps(s, [])
        self.assertEqual(len(jumps), 1)
        self.assertEqual((jumps[0]['direction'], jumps[0]['explained']), ('back', False))
        self.assertAlmostEqual(jumps[0]['seconds'], -20.0, places=1)

    def test_jump_after_seek_is_explained(self):
        s = run(0, 1_000_000, 2) + run(2100, 1_000_000 + 2100 + 30000, 2)
        jumps = A.detect_jumps(s, [{'t': 2050, 'kind': 'seekToTime'}])
        self.assertEqual((jumps[0]['direction'], jumps[0]['explained'], jumps[0]['causes']), ('forward', True, ['seekToTime']))

    def test_pause_and_gaps_are_ignored(self):
        s = run(0, 1_000_000, 1) + [dict(x, video=dict(x['video'], paused=True)) for x in run(1100, 1_000_000 + 5000, 1)] + run(3000, 1_000_000 + 9000, 1)
        self.assertEqual(A.detect_jumps(s, []), [])

    def test_slow_progress_is_a_stall_not_a_jump(self):
        s = run(0, 1_000_000, 1) + run(1100, 1_000_000 + 1000, 1)
        self.assertEqual(A.detect_jumps(s, []), [])


class Stalls(unittest.TestCase):
    def test_a_pause_in_progress_is_found(self):
        a = run(0, 1_000_000, 2)
        stuck = [sample(2100 + i * 100, a[-1]['video']['abs']) for i in range(15)]
        b = run(3600, a[-1]['video']['abs'] + 100, 1)
        found = A.stalls(a + stuck + b)
        self.assertEqual(len(found), 1)
        self.assertTrue(1300 <= found[0]['ms'] <= 1700, found)

    def test_steady_playback_has_none(self):
        self.assertEqual(A.stalls(run(0, 1_000_000, 5)), [])


class Settle(unittest.TestCase):
    def test_lands_on_target(self):
        s = [sample(i * 100, 5_000_000 + i * 100, seeking=i < 3) for i in range(60)]
        t = A.settle_time(s, 0, 5_000_000)
        self.assertTrue(t is not None and t <= 400, t)

    def test_lands_in_the_wrong_place(self):
        s = [sample(i * 100, 5_000_000 - 20000 + i * 100) for i in range(160)]
        self.assertIsNone(A.settle_time(s, 0, 5_000_000))


class Coverage(unittest.TestCase):
    def snap(self, t, *segments):
        return {'t': t, 'segments': [{'camera': 'a', 'start': s, 'end': e, 'open': False, 'closing': False, 'file': 'f'} for s, e in segments]}

    def test_growing_and_replacing_is_fine(self):
        timeline = [self.snap(0, (0, 60000), (60000, 70000)), self.snap(1000, (0, 60000), (60000, 80000)),
                    self.snap(2000, (0, 60000), (60000, 62000), (61000, 120000))]
        self.assertEqual(A.coverage_lost(timeline), [])

    def test_a_piece_that_disappears_is_found(self):
        timeline = [self.snap(0, (0, 60000), (60000, 90000)), self.snap(1000, (0, 60000))]
        lost = A.coverage_lost(timeline)
        self.assertEqual(len(lost), 1)
        self.assertEqual(lost[0]['largest_piece_ms'], 30000)

    def test_small_rounding_is_tolerated(self):
        timeline = [self.snap(0, (0, 60000)), self.snap(1000, (1000, 60000))]
        self.assertEqual(A.coverage_lost(timeline), [])


if __name__ == '__main__':
    unittest.main()
